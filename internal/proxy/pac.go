package proxy

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
)

const (
	defaultPACEvalTimeout  = 150 * time.Millisecond
	defaultPACFetchTimeout = 5 * time.Second
	maxPACScriptBytes      = 2 << 20 // 2 MB cap to prevent OOM on giant PAC responses
	pacLRUCapacity         = 512
	pacDNSTimeout          = 50 * time.Millisecond
)

// PACRoute represents a single parsed route directive returned by FindProxyForURL.
// Type is one of "DIRECT", "PROXY", or "SOCKS5".
type PACRoute struct {
	Type    string `json:"type"`
	Address string `json:"address,omitempty"`
}

type pacCacheEntry struct {
	key    string
	routes []PACRoute
}

// PACEngine evaluates a Proxy Auto-Config (PAC) script in an isolated pure-Go
// goja JavaScript runtime with timeout protection and an LRU result cache.
type PACEngine struct {
	sourceURL   string
	program     *goja.Program
	evalTimeout time.Duration
	dnsLookup   func(ctx context.Context, host string) ([]net.IPAddr, error)

	mu           sync.Mutex
	vm           *goja.Runtime
	fn           goja.Callable
	evalDNSCache map[string]string

	cacheMu   sync.Mutex
	cacheMap  map[string]*list.Element
	cacheList *list.List
	cacheCap  int
}

// NewPACEngineFromScript compiles and initializes a PAC engine from raw JavaScript source.
func NewPACEngineFromScript(script string, sourceURL string) (*PACEngine, error) {
	if strings.TrimSpace(script) == "" {
		return nil, errors.New("pac script is empty")
	}

	programName := sourceURL
	if programName == "" {
		programName = "proxy.pac"
	}

	program, err := goja.Compile(programName, script, false)
	if err != nil {
		return nil, fmt.Errorf("compile pac script: %w", err)
	}

	engine := &PACEngine{
		sourceURL:   sourceURL,
		program:     program,
		evalTimeout: defaultPACEvalTimeout,
		dnsLookup:   (&net.Resolver{}).LookupIPAddr,
		cacheMap:    make(map[string]*list.Element, pacLRUCapacity),
		cacheList:   list.New(),
		cacheCap:    pacLRUCapacity,
	}

	if err := engine.resetVM(); err != nil {
		return nil, err
	}

	return engine, nil
}

// NewPACEngineFromURL fetches a PAC script directly (bypassing any system proxy)
// and initializes a PACEngine from its contents.
func NewPACEngineFromURL(ctx context.Context, pacURL string) (*PACEngine, error) {
	if strings.TrimSpace(pacURL) == "" {
		return nil, errors.New("pac url is empty")
	}

	parsed, err := url.Parse(pacURL)
	if err != nil {
		return nil, fmt.Errorf("invalid pac url: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("unsupported pac url scheme %q", parsed.Scheme)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pacURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create pac request: %w", err)
	}

	// Always use a direct transport (Proxy: nil) so fetching the PAC script
	// never recurses through the system proxy.
	client := &http.Client{
		Timeout: defaultPACFetchTimeout,
		Transport: &http.Transport{
			Proxy: nil,
		},
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch pac script: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch pac script: unexpected status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPACScriptBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read pac script: %w", err)
	}
	if len(body) > maxPACScriptBytes {
		return nil, fmt.Errorf("pac script exceeds %d bytes limit", maxPACScriptBytes)
	}

	return NewPACEngineFromScript(string(body), pacURL)
}

// SourceURL returns the PAC script origin URL passed when constructing the engine.
func (e *PACEngine) SourceURL() string {
	if e == nil {
		return ""
	}
	return e.sourceURL
}

// Resolve evaluates FindProxyForURL(rawURL, host) and returns normalized PAC routes.
func (e *PACEngine) Resolve(rawURL, host string) ([]PACRoute, error) {
	if e == nil {
		return nil, errors.New("pac engine is nil")
	}
	cacheKey := rawURL + "\x00" + host
	if cached, ok := e.getCached(cacheKey); ok {
		return cached, nil
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	// Re-check cache in case another goroutine populated it while waiting for e.mu.
	if cached, ok := e.getCached(cacheKey); ok {
		return cached, nil
	}

	vm := e.vm
	fn := e.fn
	if vm == nil || fn == nil {
		if err := e.resetVM(); err != nil {
			return nil, err
		}
		vm = e.vm
		fn = e.fn
	}

	e.evalDNSCache = make(map[string]string)
	defer func() {
		e.evalDNSCache = nil
	}()

	val, timedOut, err := runWithTimeout(vm, e.evalTimeout, func() (goja.Value, error) {
		return fn(goja.Undefined(), vm.ToValue(rawURL), vm.ToValue(host))
	})
	if err != nil {
		var intErr *goja.InterruptedError
		if timedOut || errors.As(err, &intErr) {
			// Recreate the VM cleanly so future Resolve calls are never left interrupted.
			_ = e.resetVM()
			return nil, fmt.Errorf("pac evaluation timed out: %w", err)
		}
		return nil, fmt.Errorf("pac evaluation failed: %w", err)
	}

	if val == nil || goja.IsUndefined(val) || goja.IsNull(val) {
		return nil, errors.New("FindProxyForURL returned empty value")
	}

	routes, err := parsePACResult(val.String())
	if err != nil {
		return nil, err
	}

	e.putCached(cacheKey, routes)
	return cloneRoutes(routes), nil
}

func (e *PACEngine) resetVM() error {
	vm := goja.New()
	registerPACHelpers(vm, e)

	e.evalDNSCache = make(map[string]string)
	_, timedOut, err := runWithTimeout(vm, e.evalTimeout, func() (goja.Value, error) {
		return vm.RunProgram(e.program)
	})
	e.evalDNSCache = nil
	if err != nil {
		var intErr *goja.InterruptedError
		if timedOut || errors.As(err, &intErr) {
			return fmt.Errorf("pac script initialization timed out: %w", err)
		}
		return fmt.Errorf("execute pac script: %w", err)
	}

	fn, ok := goja.AssertFunction(vm.Get("FindProxyForURL"))
	if !ok {
		return errors.New("pac script does not define FindProxyForURL function")
	}

	e.vm = vm
	e.fn = fn
	return nil
}

func runWithTimeout(vm *goja.Runtime, timeout time.Duration, exec func() (goja.Value, error)) (goja.Value, bool, error) {
	var timerMu sync.Mutex
	finished := false
	timedOut := false

	timer := time.AfterFunc(timeout, func() {
		timerMu.Lock()
		if !finished {
			timedOut = true
			vm.Interrupt("pac timeout")
		}
		timerMu.Unlock()
	})

	val, err := exec()

	timerMu.Lock()
	finished = true
	timer.Stop()
	vm.ClearInterrupt()
	wasTimedOut := timedOut
	timerMu.Unlock()

	return val, wasTimedOut, err
}

func (e *PACEngine) getCached(key string) ([]PACRoute, bool) {
	e.cacheMu.Lock()
	defer e.cacheMu.Unlock()

	elem, ok := e.cacheMap[key]
	if !ok {
		return nil, false
	}
	e.cacheList.MoveToFront(elem)
	entry := elem.Value.(*pacCacheEntry)
	return cloneRoutes(entry.routes), true
}

func (e *PACEngine) putCached(key string, routes []PACRoute) {
	e.cacheMu.Lock()
	defer e.cacheMu.Unlock()

	if elem, ok := e.cacheMap[key]; ok {
		e.cacheList.MoveToFront(elem)
		elem.Value.(*pacCacheEntry).routes = cloneRoutes(routes)
		return
	}

	if e.cacheList.Len() >= e.cacheCap {
		oldest := e.cacheList.Back()
		if oldest != nil {
			e.cacheList.Remove(oldest)
			delete(e.cacheMap, oldest.Value.(*pacCacheEntry).key)
		}
	}

	entry := &pacCacheEntry{
		key:    key,
		routes: cloneRoutes(routes),
	}
	elem := e.cacheList.PushFront(entry)
	e.cacheMap[key] = elem
}

func cloneRoutes(routes []PACRoute) []PACRoute {
	out := make([]PACRoute, len(routes))
	copy(out, routes)
	return out
}

func parsePACResult(raw string) ([]PACRoute, error) {
	parts := strings.Split(raw, ";")
	routes := make([]PACRoute, 0, len(parts))

	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		fields := strings.Fields(trimmed)
		keyword := strings.ToUpper(fields[0])

		switch keyword {
		case "DIRECT":
			if len(fields) != 1 {
				return nil, fmt.Errorf("invalid DIRECT directive %q", trimmed)
			}
			routes = append(routes, PACRoute{Type: "DIRECT"})
		case "PROXY", "HTTP", "HTTPS":
			if len(fields) != 2 || fields[1] == "" {
				return nil, fmt.Errorf("invalid %s directive %q", keyword, trimmed)
			}
			routes = append(routes, PACRoute{Type: "PROXY", Address: fields[1]})
		case "SOCKS", "SOCKS5":
			if len(fields) != 2 || fields[1] == "" {
				return nil, fmt.Errorf("invalid %s directive %q", keyword, trimmed)
			}
			routes = append(routes, PACRoute{Type: "SOCKS5", Address: fields[1]})
		default:
			return nil, fmt.Errorf("unsupported pac directive %q", trimmed)
		}
	}

	if len(routes) == 0 {
		return nil, fmt.Errorf("empty pac result %q", raw)
	}
	return routes, nil
}

func registerPACHelpers(vm *goja.Runtime, engine *PACEngine) {
	_ = vm.Set("isPlainHostName", func(call goja.FunctionCall) goja.Value {
		host := pacArgString(call, 0)
		return vm.ToValue(!strings.Contains(host, "."))
	})

	_ = vm.Set("dnsDomainIs", func(call goja.FunctionCall) goja.Value {
		host := strings.ToLower(pacArgString(call, 0))
		domain := strings.ToLower(pacArgString(call, 1))
		if domain == "" {
			return vm.ToValue(false)
		}
		return vm.ToValue(strings.HasSuffix(host, domain))
	})

	_ = vm.Set("localHostOrDomainIs", func(call goja.FunctionCall) goja.Value {
		host := strings.ToLower(pacArgString(call, 0))
		hostdom := strings.ToLower(pacArgString(call, 1))
		if host == "" || hostdom == "" {
			return vm.ToValue(false)
		}
		if host == hostdom {
			return vm.ToValue(true)
		}
		return vm.ToValue(!strings.Contains(host, ".") && strings.HasPrefix(hostdom, host+"."))
	})

	_ = vm.Set("isResolvable", func(call goja.FunctionCall) goja.Value {
		host := pacArgString(call, 0)
		return vm.ToValue(engine.pacDNSResolve(host) != "")
	})

	_ = vm.Set("dnsResolve", func(call goja.FunctionCall) goja.Value {
		host := pacArgString(call, 0)
		return vm.ToValue(engine.pacDNSResolve(host))
	})

	_ = vm.Set("isInNet", func(call goja.FunctionCall) goja.Value {
		host := pacArgString(call, 0)
		pattern := pacArgString(call, 1)
		mask := pacArgString(call, 2)
		return vm.ToValue(engine.pacIsInNet(host, pattern, mask))
	})

	_ = vm.Set("myIpAddress", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(pacMyIPAddress())
	})

	_ = vm.Set("dnsDomainLevels", func(call goja.FunctionCall) goja.Value {
		host := pacArgString(call, 0)
		return vm.ToValue(strings.Count(host, "."))
	})

	_ = vm.Set("shExpMatch", func(call goja.FunctionCall) goja.Value {
		str := pacArgString(call, 0)
		shexp := pacArgString(call, 1)
		return vm.ToValue(pacShExpMatch(str, shexp))
	})

	_ = vm.Set("weekdayRange", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(pacWeekdayRange(call.Arguments, time.Now()))
	})

	_ = vm.Set("dateRange", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(pacDateRange(call.Arguments, time.Now()))
	})

	_ = vm.Set("timeRange", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(pacTimeRange(call.Arguments, time.Now()))
	})
}

func pacArgString(call goja.FunctionCall, idx int) string {
	if idx >= len(call.Arguments) {
		return ""
	}
	v := call.Arguments[idx]
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return ""
	}
	return v.String()
}

func trimHostBrackets(host string) string {
	host = strings.TrimSpace(host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		return host[1 : len(host)-1]
	}
	return host
}

func (e *PACEngine) pacDNSResolve(host string) string {
	h := trimHostBrackets(host)
	if h == "" {
		return ""
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.String()
	}

	cacheKey := strings.ToLower(h)
	if e != nil && e.evalDNSCache != nil {
		if cached, ok := e.evalDNSCache[cacheKey]; ok {
			return cached
		}
	}

	lookup := (&net.Resolver{}).LookupIPAddr
	if e != nil && e.dnsLookup != nil {
		lookup = e.dnsLookup
	}

	ctx, cancel := context.WithTimeout(context.Background(), pacDNSTimeout)
	defer cancel()

	resolved := ""
	addrs, err := lookup(ctx, h)
	if err == nil && len(addrs) > 0 {
		resolved = addrs[0].IP.String()
		for _, a := range addrs {
			if ip4 := a.IP.To4(); ip4 != nil {
				resolved = ip4.String()
				break
			}
		}
	}

	if e != nil && e.evalDNSCache != nil {
		e.evalDNSCache[cacheKey] = resolved
	}
	return resolved
}

func (e *PACEngine) pacIsInNet(host, pattern, mask string) bool {
	resolved := e.pacDNSResolve(host)
	if resolved == "" {
		return false
	}

	ip := net.ParseIP(resolved)
	patIP := net.ParseIP(trimHostBrackets(pattern))
	maskIP := net.ParseIP(trimHostBrackets(mask))
	if ip == nil || patIP == nil || maskIP == nil {
		return false
	}

	ip4 := ip.To4()
	pat4 := patIP.To4()
	mask4 := maskIP.To4()
	if ip4 == nil || pat4 == nil || mask4 == nil {
		return false
	}

	for i := 0; i < 4; i++ {
		if (ip4[i] & mask4[i]) != (pat4[i] & mask4[i]) {
			return false
		}
	}
	return true
}

func pacMyIPAddress() string {
	conn, err := net.DialTimeout("udp4", "8.8.8.8:80", 50*time.Millisecond)
	if err == nil {
		defer conn.Close()
		if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP != nil && !addr.IP.IsLoopback() {
			if ip4 := addr.IP.To4(); ip4 != nil {
				return ip4.String()
			}
		}
	}

	addrs, err := net.InterfaceAddrs()
	if err == nil {
		for _, a := range addrs {
			if ipNet, ok := a.(*net.IPNet); ok && !ipNet.IP.IsLoopback() {
				if ip4 := ipNet.IP.To4(); ip4 != nil {
					return ip4.String()
				}
			}
		}
	}
	return "127.0.0.1"
}

func pacShExpMatch(str, shexp string) bool {
	var b strings.Builder
	b.WriteString("(?s)^")
	for i := 0; i < len(shexp); i++ {
		switch shexp[i] {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteByte('.')
		default:
			b.WriteString(regexp.QuoteMeta(shexp[i : i+1]))
		}
	}
	b.WriteByte('$')
	re, err := regexp.Compile(b.String())
	if err != nil {
		return false
	}
	return re.MatchString(str)
}

func pacExtractGMT(args []goja.Value, now time.Time) ([]goja.Value, time.Time) {
	if len(args) > 0 {
		last := args[len(args)-1]
		if last != nil && !goja.IsUndefined(last) && !goja.IsNull(last) && strings.EqualFold(last.String(), "GMT") {
			return args[:len(args)-1], now.UTC()
		}
	}
	return args, now
}

var pacWeekdays = map[string]int{
	"SUN": 0,
	"MON": 1,
	"TUE": 2,
	"WED": 3,
	"THU": 4,
	"FRI": 5,
	"SAT": 6,
}

func pacWeekdayRange(rawArgs []goja.Value, now time.Time) bool {
	args, t := pacExtractGMT(rawArgs, now)
	if len(args) == 0 || len(args) > 2 {
		return false
	}

	w1, ok1 := pacWeekdays[strings.ToUpper(args[0].String())]
	if !ok1 {
		return false
	}
	today := int(t.Weekday())
	if len(args) == 1 {
		return today == w1
	}

	w2, ok2 := pacWeekdays[strings.ToUpper(args[1].String())]
	if !ok2 {
		return false
	}
	if w1 <= w2 {
		return today >= w1 && today <= w2
	}
	return today >= w1 || today <= w2
}

var pacMonths = map[string]int{
	"JAN": 1, "FEB": 2, "MAR": 3, "APR": 4,
	"MAY": 5, "JUN": 6, "JUL": 7, "AUG": 8,
	"SEP": 9, "OCT": 10, "NOV": 11, "DEC": 12,
}

func pacParseMonth(v goja.Value) (int, bool) {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return 0, false
	}
	m, ok := pacMonths[strings.ToUpper(strings.TrimSpace(v.String()))]
	return m, ok
}

func pacParseInt(v goja.Value) (int, bool) {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(v.String()))
	if err != nil {
		return 0, false
	}
	return n, true
}

func pacDateRange(rawArgs []goja.Value, now time.Time) bool {
	args, t := pacExtractGMT(rawArgs, now)
	curDay := t.Day()
	curMon := int(t.Month())
	curYear := t.Year()

	switch len(args) {
	case 1:
		if m, ok := pacParseMonth(args[0]); ok {
			return curMon == m
		}
		if n, ok := pacParseInt(args[0]); ok {
			if n >= 1 && n <= 31 {
				return curDay == n
			}
			return curYear == n
		}
	case 2:
		if m1, ok1 := pacParseMonth(args[0]); ok1 {
			if m2, ok2 := pacParseMonth(args[1]); ok2 {
				return pacInWrapRange(curMon, m1, m2)
			}
			return false
		}
		n1, ok1 := pacParseInt(args[0])
		n2, ok2 := pacParseInt(args[1])
		if !ok1 || !ok2 {
			return false
		}
		if n1 <= 31 && n2 <= 31 {
			return pacInWrapRange(curDay, n1, n2)
		}
		return curYear >= n1 && curYear <= n2
	case 4:
		// (day1, mon1, day2, mon2) or (mon1, year1, mon2, year2)
		if m1, ok1 := pacParseMonth(args[0]); ok1 {
			y1, okY1 := pacParseInt(args[1])
			m2, ok2 := pacParseMonth(args[2])
			y2, okY2 := pacParseInt(args[3])
			if !okY1 || !ok2 || !okY2 {
				return false
			}
			curYM := curYear*12 + curMon
			startYM := y1*12 + m1
			endYM := y2*12 + m2
			return curYM >= startYM && curYM <= endYM
		}
		d1, okD1 := pacParseInt(args[0])
		m1, okM1 := pacParseMonth(args[1])
		d2, okD2 := pacParseInt(args[2])
		m2, okM2 := pacParseMonth(args[3])
		if !okD1 || !okM1 || !okD2 || !okM2 {
			return false
		}
		curMD := curMon*100 + curDay
		startMD := m1*100 + d1
		endMD := m2*100 + d2
		return pacInWrapRange(curMD, startMD, endMD)
	case 6:
		d1, okD1 := pacParseInt(args[0])
		m1, okM1 := pacParseMonth(args[1])
		y1, okY1 := pacParseInt(args[2])
		d2, okD2 := pacParseInt(args[3])
		m2, okM2 := pacParseMonth(args[4])
		y2, okY2 := pacParseInt(args[5])
		if !okD1 || !okM1 || !okY1 || !okD2 || !okM2 || !okY2 {
			return false
		}
		curDate := time.Date(curYear, time.Month(curMon), curDay, 0, 0, 0, 0, t.Location())
		startDate := time.Date(y1, time.Month(m1), d1, 0, 0, 0, 0, t.Location())
		endDate := time.Date(y2, time.Month(m2), d2, 0, 0, 0, 0, t.Location())
		return !curDate.Before(startDate) && !curDate.After(endDate)
	}
	return false
}

func pacTimeRange(rawArgs []goja.Value, now time.Time) bool {
	args, t := pacExtractGMT(rawArgs, now)
	curSec := t.Hour()*3600 + t.Minute()*60 + t.Second()

	var startSec, endSec int
	switch len(args) {
	case 1:
		h, ok := pacParseInt(args[0])
		if !ok {
			return false
		}
		startSec = h * 3600
		endSec = h*3600 + 59*60 + 59
	case 2:
		h1, ok1 := pacParseInt(args[0])
		h2, ok2 := pacParseInt(args[1])
		if !ok1 || !ok2 {
			return false
		}
		startSec = h1 * 3600
		if h1 == h2 {
			endSec = h2*3600 + 59*60 + 59
		} else {
			endSec = h2 * 3600
		}
	case 4:
		h1, ok1 := pacParseInt(args[0])
		m1, ok2 := pacParseInt(args[1])
		h2, ok3 := pacParseInt(args[2])
		m2, ok4 := pacParseInt(args[3])
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return false
		}
		startSec = h1*3600 + m1*60
		endSec = h2*3600 + m2*60 + 59
	case 6:
		h1, ok1 := pacParseInt(args[0])
		m1, ok2 := pacParseInt(args[1])
		s1, ok3 := pacParseInt(args[2])
		h2, ok4 := pacParseInt(args[3])
		m2, ok5 := pacParseInt(args[4])
		s2, ok6 := pacParseInt(args[5])
		if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 {
			return false
		}
		startSec = h1*3600 + m1*60 + s1
		endSec = h2*3600 + m2*60 + s2
	default:
		return false
	}

	return pacInWrapRange(curSec, startSec, endSec)
}

func pacInWrapRange(val, start, end int) bool {
	if start <= end {
		return val >= start && val <= end
	}
	return val >= start || val <= end
}
