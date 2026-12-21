package proxy

const (
	// DefaultPort is the default listening port for the embedded proxy server.
	DefaultPort = 8899

	// DefaultMaxEntries is the default ring buffer capacity for captured sessions.
	DefaultMaxEntries = 3000
	// MinMaxEntries is the minimum allowed ring buffer capacity.
	MinMaxEntries = 500
	// MaxMaxEntries is the maximum allowed ring buffer capacity.
	MaxMaxEntries = 10000

	// DefaultMaxBodyBytes is the per-entry in-memory body capture limit (2 MiB).
	DefaultMaxBodyBytes = 2 << 20

	// DefaultBreakpointTimeoutSec is the default timeout before a paused breakpoint auto-continues.
	DefaultBreakpointTimeoutSec = 120

	// MaxWSFramesPerConn caps stored WebSocket frames per connection.
	MaxWSFramesPerConn = 1000
	// MaxWSFrameBytes caps individual stored WebSocket frame payloads (256 KiB).
	MaxWSFrameBytes = 256 << 10

	// HttpsDecryptAllExceptBlacklist decrypts all HTTPS hosts except those matching HttpsBlacklist.
	HttpsDecryptAllExceptBlacklist = "all_except_blacklist"
	// HttpsDecryptWhitelistOnly decrypts only HTTPS hosts matching HttpsWhitelist.
	HttpsDecryptWhitelistOnly = "whitelist_only"

	// AppFilterModeAll captures traffic from all applications.
	AppFilterModeAll = "all"
	// AppFilterModeSelectedOnly captures and decrypts only traffic from SelectedApps; other apps pass through silently.
	AppFilterModeSelectedOnly = "selected_only"

	// UpstreamModeAuto automatically detects and chains existing system proxies.
	UpstreamModeAuto = "auto"
	// UpstreamModeDirect connects directly to target hosts without an upstream proxy.
	UpstreamModeDirect = "direct"
	// UpstreamModeHTTP forwards traffic through a manually configured HTTP upstream proxy.
	UpstreamModeHTTP = "http"
	// UpstreamModeSOCKS5 forwards traffic through a manually configured SOCKS5 upstream proxy.
	UpstreamModeSOCKS5 = "socks5"

	// Rule types across the 6-stage interception pipeline.
	RuleTypeMapRemote          = "map_remote"
	RuleTypeMapLocal           = "map_local"
	RuleTypeMock               = "mock"
	RuleTypeRewriteRequest     = "rewrite_request"
	RuleTypeRewriteResponse    = "rewrite_response"
	RuleTypeBreakpointRequest  = "breakpoint_request"
	RuleTypeBreakpointResponse = "breakpoint_response"

	// Rule URL match strategies.
	MatchTypeWildcard = "wildcard"
	MatchTypeRegex    = "regex"
	MatchTypeContains = "contains"

	// Breakpoint lifecycle stages and resolution actions.
	BreakpointStageRequest   = "request"
	BreakpointStageResponse  = "response"
	BreakpointActionContinue = "continue"
	BreakpointActionAbort    = "abort"
)

// DefaultHTTPSBlacklist lists domains that use strong certificate pinning or system services
// and therefore bypass HTTPS MITM decryption by default.
var DefaultHTTPSBlacklist = []string{
	"*.apple.com",
	"*.icloud.com",
	"*.mzstatic.com",
	"*.push.apple.com",
	"ocsp.*",
	"*.digicert.com",
	"*.verisign.com",
	"*.alipay.com",
	"*.tenpay.com",
}

// KeyValue represents an ordered key-value pair for headers, query parameters, and cookies.
type KeyValue struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// UpstreamConfig defines how the proxy connects to upstream servers.
type UpstreamConfig struct {
	Mode     string `json:"mode"` // auto | direct | http | socks5
	Address  string `json:"address"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

// ThrottleConfig controls client-side bandwidth throttling and artificial latency.
type ThrottleConfig struct {
	Enabled      bool     `json:"enabled"`
	Preset       string   `json:"preset"` // none | wifi | 4g | 3g | custom
	DownlinkKbps int      `json:"downlinkKbps"`
	UplinkKbps   int      `json:"uplinkKbps"`
	LatencyMs    int      `json:"latencyMs"`
	JitterMs     int      `json:"jitterMs"`
	MatchDomains []string `json:"matchDomains"`
}

// HeaderMod describes an operation on an HTTP header or query parameter.
type HeaderMod struct {
	Op    string `json:"op"` // set | add | remove
	Key   string `json:"key"`
	Value string `json:"value"`
}

// BodyMod describes a text or regex rewrite applied to an HTTP body.
type BodyMod struct {
	Mode    string `json:"mode"` // none | replace_all | regex_replace | string_replace
	Find    string `json:"find"`
	Replace string `json:"replace"`
	Content string `json:"content"`
}

// Rule configures a single interception, mapping, rewrite, mock, or breakpoint rule.
type Rule struct {
	ID            string      `json:"id"`
	Name          string      `json:"name"`
	Enabled       bool        `json:"enabled"`
	Type          string      `json:"type"`
	Methods       []string    `json:"methods"`
	MatchType     string      `json:"matchType"` // wildcard | regex | contains
	Pattern       string      `json:"pattern"`
	TargetURL     string      `json:"targetUrl,omitempty"`
	PreservePath  bool        `json:"preservePath,omitempty"`
	LocalPath     string      `json:"localPath,omitempty"`
	IsDir         bool        `json:"isDir,omitempty"`
	MockStatus    int         `json:"mockStatus,omitempty"`
	MockHeaders   []KeyValue  `json:"mockHeaders,omitempty"`
	MockBody      string      `json:"mockBody,omitempty"`
	RewriteStatus int         `json:"rewriteStatus,omitempty"`
	HeaderMods    []HeaderMod `json:"headerMods,omitempty"`
	QueryMods     []HeaderMod `json:"queryMods,omitempty"`
	BodyMod       BodyMod     `json:"bodyMod,omitempty"`
}

// RuleGroup groups related rules with a shared enabled toggle.
type RuleGroup struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Rules   []Rule `json:"rules"`
}

// ProxyConfig holds persisted proxy settings, interception rules, and safety limits.
type ProxyConfig struct {
	Port                   int            `json:"port"`
	AllowLAN               bool           `json:"allowLAN"`
	SystemProxyOnStart     bool           `json:"systemProxyOnStart"`
	HttpsDecryptEnabled    bool           `json:"httpsDecryptEnabled"`
	HttpsDecryptMode       string         `json:"httpsDecryptMode"` // all_except_blacklist | whitelist_only
	HttpsBlacklist         []string       `json:"httpsBlacklist"`
	HttpsWhitelist         []string       `json:"httpsWhitelist"`
	VerifyUpstreamTLS      bool           `json:"verifyUpstreamTLS"`
	IgnoreUpstreamTLSHosts []string       `json:"ignoreUpstreamTLSHosts"`
	Upstream               UpstreamConfig `json:"upstream"`
	Throttle               ThrottleConfig `json:"throttle"`
	BreakpointsEnabled     bool           `json:"breakpointsEnabled"`
	BreakpointTimeoutSec   int            `json:"breakpointTimeoutSec"`
	MaxEntries             int            `json:"maxEntries"`
	MaxBodyBytes           int            `json:"maxBodyBytes"`
	AppFilterMode          string         `json:"appFilterMode"` // all | selected_only
	SelectedApps           []string       `json:"selectedApps"`
	RuleGroups             []RuleGroup    `json:"ruleGroups"`
}

// SkippedRuleInfo explains why a matching rule was bypassed for safety or streaming limits.
type SkippedRuleInfo struct {
	RuleName string `json:"ruleName"`
	Stage    string `json:"stage"`
	Reason   string `json:"reason"`
}

// WSFrame captures a single WebSocket message frame on a proxied connection.
type WSFrame struct {
	ID            string `json:"id"`
	Seq           int64  `json:"seq"`
	Direction     string `json:"direction"` // send | recv
	Opcode        int    `json:"opcode"`
	Type          string `json:"type"` // text | binary | close | ping | pong
	Payload       string `json:"payload"`
	PayloadBase64 string `json:"payloadBase64,omitempty"`
	Size          int    `json:"size"`
	Truncated     bool   `json:"truncated"`
	TimestampMs   int64  `json:"timestampMs"`
}

// EntryTiming records phase durations in milliseconds for a captured exchange.
type EntryTiming struct {
	DNSMs      int64 `json:"dnsMs"`
	ConnectMs  int64 `json:"connectMs"`
	TLSMs      int64 `json:"tlsMs"`
	TTFBMs     int64 `json:"ttfbMs"`
	DownloadMs int64 `json:"downloadMs"`
	TotalMs    int64 `json:"totalMs"`
}

// EntrySummary contains lightweight metadata pushed to the UI list in batches.
type EntrySummary struct {
	ID                  string   `json:"id"`
	Seq                 int64    `json:"seq"`
	Method              string   `json:"method"`
	Scheme              string   `json:"scheme"`
	Host                string   `json:"host"`
	Path                string   `json:"path"`
	URL                 string   `json:"url"`
	Status              int      `json:"status"`
	StatusText          string   `json:"statusText,omitempty"`
	ContentType         string   `json:"contentType"`
	ReqSize             int64    `json:"reqSize"`
	ResSize             int64    `json:"resSize"`
	DurationMs          int64    `json:"durationMs"`
	StartedAt           int64    `json:"startedAt"`
	Protocol            string   `json:"protocol"`
	IsTunnel            bool     `json:"isTunnel"`
	IsWebSocket         bool     `json:"isWebSocket"`
	MatchedRules        []string `json:"matchedRules"`
	HasError            bool     `json:"hasError"`
	Imported            bool     `json:"imported"`
	ClientAddr          string   `json:"clientAddr,omitempty"`
	AppName             string   `json:"appName,omitempty"`
	ProcessPID          int      `json:"processPid,omitempty"`
	SSLPinningSuspected bool     `json:"sslPinningSuspected,omitempty"`
	UpstreamTLSError    bool     `json:"upstreamTLSError,omitempty"`
}

// EntryDetail holds full headers, decoded bodies, WebSocket frames, and diagnostics for a session.
type EntryDetail struct {
	ID                  string            `json:"id"`
	Seq                 int64             `json:"seq"`
	Method              string            `json:"method"`
	Scheme              string            `json:"scheme"`
	Host                string            `json:"host"`
	Path                string            `json:"path"`
	URL                 string            `json:"url"`
	MappedURL           string            `json:"mappedUrl,omitempty"`
	Status              int               `json:"status"`
	StatusText          string            `json:"statusText,omitempty"`
	ContentType         string            `json:"contentType"`
	ReqSize             int64             `json:"reqSize"`
	ResSize             int64             `json:"resSize"`
	DurationMs          int64             `json:"durationMs"`
	StartedAt           int64             `json:"startedAt"`
	Protocol            string            `json:"protocol"`
	IsTunnel            bool              `json:"isTunnel"`
	IsWebSocket         bool              `json:"isWebSocket"`
	MatchedRules        []string          `json:"matchedRules"`
	HasError            bool              `json:"hasError"`
	ErrorMessage        string            `json:"errorMessage,omitempty"`
	Imported            bool              `json:"imported"`
	ClientAddr          string            `json:"clientAddr,omitempty"`
	AppName             string            `json:"appName,omitempty"`
	ProcessPID          int               `json:"processPid,omitempty"`
	SSLPinningSuspected bool              `json:"sslPinningSuspected,omitempty"`
	UpstreamTLSError    bool              `json:"upstreamTLSError,omitempty"`
	QueryParams         []KeyValue        `json:"queryParams"`
	ReqHeaders          []KeyValue        `json:"reqHeaders"`
	ReqCookies          []KeyValue        `json:"reqCookies"`
	ReqBody             string            `json:"reqBody"`
	ReqBodyBase64       string            `json:"reqBodyBase64,omitempty"`
	ReqBodyIsBinary     bool              `json:"reqBodyIsBinary"`
	ReqBodyTruncated    bool              `json:"reqBodyTruncated"`
	ReqContentEncoding  string            `json:"reqContentEncoding,omitempty"`
	ResHeaders          []KeyValue        `json:"resHeaders"`
	ResCookies          []KeyValue        `json:"resCookies"`
	ResBody             string            `json:"resBody"`
	ResBodyBase64       string            `json:"resBodyBase64,omitempty"`
	ResBodyIsBinary     bool              `json:"resBodyIsBinary"`
	ResBodyTruncated    bool              `json:"resBodyTruncated"`
	BodyTruncated       bool              `json:"bodyTruncated"`
	ResContentEncoding  string            `json:"resContentEncoding,omitempty"`
	ResRawSize          int64             `json:"resRawSize"`
	SkippedRules        []SkippedRuleInfo `json:"skippedRules"`
	WSFrames            []WSFrame         `json:"wsFrames"`
	Timing              EntryTiming       `json:"timing"`
	RemoteAddr          string            `json:"remoteAddr,omitempty"`
	UpstreamUsed        string            `json:"upstreamUsed,omitempty"`
}

// Summary extracts the lightweight EntrySummary projection of EntryDetail.
func (d EntryDetail) Summary() EntrySummary {
	return EntrySummary{
		ID:                  d.ID,
		Seq:                 d.Seq,
		Method:              d.Method,
		Scheme:              d.Scheme,
		Host:                d.Host,
		Path:                d.Path,
		URL:                 d.URL,
		Status:              d.Status,
		StatusText:          d.StatusText,
		ContentType:         d.ContentType,
		ReqSize:             d.ReqSize,
		ResSize:             d.ResSize,
		DurationMs:          d.DurationMs,
		StartedAt:           d.StartedAt,
		Protocol:            d.Protocol,
		IsTunnel:            d.IsTunnel,
		IsWebSocket:         d.IsWebSocket,
		MatchedRules:        d.MatchedRules,
		HasError:            d.HasError,
		Imported:            d.Imported,
		ClientAddr:          d.ClientAddr,
		AppName:             d.AppName,
		ProcessPID:          d.ProcessPID,
		SSLPinningSuspected: d.SSLPinningSuspected,
		UpstreamTLSError:    d.UpstreamTLSError,
	}
}

// BreakpointItem represents a paused request or response awaiting user resolution.
type BreakpointItem struct {
	ID         string     `json:"id"`
	EntryID    string     `json:"entryId"`
	Stage      string     `json:"stage"` // request | response
	RuleName   string     `json:"ruleName"`
	Method     string     `json:"method"`
	URL        string     `json:"url"`
	Status     int        `json:"status,omitempty"`
	Headers    []KeyValue `json:"headers"`
	Body       string     `json:"body"`
	BodyBase64 string     `json:"bodyBase64,omitempty"`
	IsBinary   bool       `json:"isBinary"`
	TimeoutSec int        `json:"timeoutSec"`
	ExpiresAt  int64      `json:"expiresAt"`
	CreatedAt  int64      `json:"createdAt"`
}

// BreakpointDecision conveys the user's edited payload and action to resume a breakpoint.
type BreakpointDecision struct {
	ID           string     `json:"id"`
	Action       string     `json:"action"` // continue | abort
	Method       string     `json:"method,omitempty"`
	URL          string     `json:"url,omitempty"`
	Status       int        `json:"status,omitempty"`
	Headers      []KeyValue `json:"headers,omitempty"`
	Body         string     `json:"body,omitempty"`
	BodyBase64   string     `json:"bodyBase64,omitempty"`
	BodyModified bool       `json:"bodyModified,omitempty"`
	AbortStatus  int        `json:"abortStatus,omitempty"`
	AbortBody    string     `json:"abortBody,omitempty"`
}

// ProxyStatus reports the live runtime state of the embedded proxy controller.
type ProxyStatus struct {
	Running            bool   `json:"running"`
	Port               int    `json:"port"`
	ListenAddr         string `json:"listenAddr"`
	AllowLAN           bool   `json:"allowLAN"`
	SystemProxyEnabled bool   `json:"systemProxyEnabled"`
	UpstreamKind       string `json:"upstreamKind"`
	UpstreamLabel      string `json:"upstreamLabel"`
	PACError           string `json:"pacError,omitempty"`
	PendingBreakpoints int    `json:"pendingBreakpoints"`
	TotalCaptured      int    `json:"totalCaptured"`
	LastError          string `json:"lastError,omitempty"`
}

// CertStatus reports the existence, trust state, and metadata of the local Root CA.
type CertStatus struct {
	Exists            bool   `json:"exists"`
	Trusted           bool   `json:"trusted"`
	CertPath          string `json:"certPath"`
	FingerprintSHA256 string `json:"fingerprintSha256"`
	CommonName        string `json:"commonName"`
	NotAfter          int64  `json:"notAfter"`
	Platform          string `json:"platform"`
	StatusMessage     string `json:"statusMessage,omitempty"`
}

// ComposeRequest specifies a custom or edited HTTP request sent through the Composer/Replay client.
type ComposeRequest struct {
	Method     string     `json:"method"`
	URL        string     `json:"url"`
	Headers    []KeyValue `json:"headers"`
	Body       string     `json:"body"`
	BodyBase64 string     `json:"bodyBase64,omitempty"`
	ApplyRules bool       `json:"applyRules"`
}

// LocalOrMockResult holds the synthesized response from a Map Local or Mock rule match.
type LocalOrMockResult struct {
	Status      int        `json:"status"`
	Headers     []KeyValue `json:"headers"`
	Body        []byte     `json:"-"`
	ContentType string     `json:"contentType"`
	Source      string     `json:"source"` // map_local | mock
	LocalPath   string     `json:"localPath,omitempty"`
	Error       string     `json:"error,omitempty"`
}
