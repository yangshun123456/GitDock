package proxy

import (
	"container/list"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	// RootCACommonName is the X.509 CommonName used for the generated GitDock Root CA.
	RootCACommonName = "GitDock Proxy Root CA"

	caCertFileName       = "ca.crt"
	caKeyFileName        = "ca.key"
	defaultLeafCacheSize = 1024
	leafRefreshMargin    = 24 * time.Hour
)

type certCacheEntry struct {
	host string
	cert *tls.Certificate
}

type certLRU struct {
	capacity int
	items    map[string]*list.Element
	order    *list.List
}

func newCertLRU(capacity int) *certLRU {
	if capacity <= 0 {
		capacity = defaultLeafCacheSize
	}
	return &certLRU{
		capacity: capacity,
		items:    make(map[string]*list.Element, capacity),
		order:    list.New(),
	}
}

func (c *certLRU) Get(host string) (*tls.Certificate, bool) {
	el, ok := c.items[host]
	if !ok {
		return nil, false
	}
	entry := el.Value.(*certCacheEntry)
	if entry.cert == nil || entry.cert.Leaf == nil || time.Now().Add(leafRefreshMargin).After(entry.cert.Leaf.NotAfter) {
		c.order.Remove(el)
		delete(c.items, host)
		return nil, false
	}
	c.order.MoveToFront(el)
	return entry.cert, true
}

func (c *certLRU) Put(host string, cert *tls.Certificate) {
	if el, ok := c.items[host]; ok {
		el.Value.(*certCacheEntry).cert = cert
		c.order.MoveToFront(el)
		return
	}
	if c.order.Len() >= c.capacity {
		oldest := c.order.Back()
		if oldest != nil {
			c.order.Remove(oldest)
			delete(c.items, oldest.Value.(*certCacheEntry).host)
		}
	}
	el := c.order.PushFront(&certCacheEntry{host: host, cert: cert})
	c.items[host] = el
}

func (c *certLRU) Clear() {
	c.items = make(map[string]*list.Element, c.capacity)
	c.order.Init()
}

// CAManager manages the local Root CA lifecycle, dynamic per-host leaf certificates,
// and OS certificate store trust detection/installation.
type CAManager struct {
	mu       sync.Mutex
	dir      string
	certPath string
	keyPath  string

	caCert            *x509.Certificate
	caKey             *rsa.PrivateKey
	caCertPEM         []byte
	fingerprintSHA256 string
	fingerprintSHA1   string

	cache *certLRU
}

// NewCAManager creates a CAManager storing ca.crt and ca.key inside dir.
// If dir is empty, DefaultProxyDir() is used.
func NewCAManager(dir string) (*CAManager, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		var err error
		dir, err = DefaultProxyDir()
		if err != nil {
			return nil, fmt.Errorf("resolve proxy dir: %w", err)
		}
	}
	dir = filepath.Clean(dir)

	m := &CAManager{
		dir:      dir,
		certPath: filepath.Join(dir, caCertFileName),
		keyPath:  filepath.Join(dir, caKeyFileName),
		cache:    newCertLRU(defaultLeafCacheSize),
	}
	// Best-effort load if CA already exists on disk; ignore missing or invalid files until EnsureCA.
	_ = m.loadCAFromDiskLocked()
	return m, nil
}

// EnsureCA loads an existing valid Root CA from disk or generates a new RSA-2048 Root CA.
func (m *CAManager) EnsureCA() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ensureCALocked()
}

// RegenerateCA creates a fresh RSA-2048 Root CA, overwrites ca.crt/ca.key, and clears the leaf cache.
func (m *CAManager) RegenerateCA() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.generateAndPersistCALocked()
}

// CertPath returns the full filesystem path to ca.crt.
func (m *CAManager) CertPath() string {
	return m.certPath
}

// CertPEM returns a copy of the Root CA certificate in PEM encoding.
func (m *CAManager) CertPEM() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.caCertPEM) == 0 {
		if err := m.loadCAFromDiskLocked(); err != nil {
			return nil, err
		}
	}
	out := make([]byte, len(m.caCertPEM))
	copy(out, m.caCertPEM)
	return out, nil
}

// FingerprintSHA256 returns the uppercase hex SHA-256 fingerprint of the Root CA, or "" if absent.
func (m *CAManager) FingerprintSHA256() string {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.caCert == nil {
		_ = m.loadCAFromDiskLocked()
	}
	return m.fingerprintSHA256
}

// GetCertForHost returns a cached or newly signed ECDSA P-256 TLS certificate for host.
func (m *CAManager) GetCertForHost(host string) (*tls.Certificate, error) {
	normHost := normalizeCertHost(host)
	if normHost == "" {
		return nil, errors.New("proxy: host must not be empty")
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.ensureCALocked(); err != nil {
		return nil, err
	}

	if cached, ok := m.cache.Get(normHost); ok {
		return cached, nil
	}

	leafCert, err := signLeafCert(normHost, m.caCert, m.caKey)
	if err != nil {
		return nil, err
	}
	m.cache.Put(normHost, leafCert)
	return leafCert, nil
}

// Status reports whether the Root CA exists on disk, its metadata, and system trust state.
func (m *CAManager) Status() CertStatus {
	m.mu.Lock()
	if m.caCert == nil {
		_ = m.loadCAFromDiskLocked()
	}
	exists := m.caCert != nil
	certPath := m.certPath
	fp256 := m.fingerprintSHA256
	fp1 := m.fingerprintSHA1
	var commonName string
	var notAfter int64
	if m.caCert != nil {
		commonName = m.caCert.Subject.CommonName
		notAfter = m.caCert.NotAfter.UnixMilli()
	}
	m.mu.Unlock()

	st := CertStatus{
		Exists:            exists,
		Trusted:           false,
		CertPath:          certPath,
		FingerprintSHA256: fp256,
		CommonName:        commonName,
		NotAfter:          notAfter,
		Platform:          runtime.GOOS,
	}
	if !exists {
		st.StatusMessage = "Root CA has not been generated yet"
		return st
	}

	trusted, err := isCertTrusted(certPath, fp256, fp1)
	if err != nil {
		st.StatusMessage = err.Error()
		return st
	}
	st.Trusted = trusted
	if trusted {
		st.StatusMessage = "Root CA is installed and trusted"
	} else {
		st.StatusMessage = "Root CA is not yet trusted by the system"
	}
	return st
}

// InstallTrusted ensures the Root CA exists and installs it into the OS trusted root store.
func (m *CAManager) InstallTrusted() error {
	if err := m.EnsureCA(); err != nil {
		return err
	}
	return installTrustedCert(m.certPath)
}

// ExportTo writes the Root CA PEM certificate to destPath.
func (m *CAManager) ExportTo(destPath string) error {
	destPath = strings.TrimSpace(destPath)
	if destPath == "" {
		return errors.New("proxy: export path must not be empty")
	}

	pemBytes, err := m.CertPEM()
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return fmt.Errorf("create export directory: %w", err)
	}
	return writeFileAtomic(destPath, pemBytes, 0o644)
}

func (m *CAManager) ensureCALocked() error {
	if m.caCert != nil && m.caKey != nil && time.Now().Add(leafRefreshMargin).Before(m.caCert.NotAfter) {
		return nil
	}
	if err := m.loadCAFromDiskLocked(); err == nil {
		return nil
	}
	return m.generateAndPersistCALocked()
}

func (m *CAManager) loadCAFromDiskLocked() error {
	certPEM, err := os.ReadFile(m.certPath)
	if err != nil {
		return err
	}
	keyPEM, err := os.ReadFile(m.keyPath)
	if err != nil {
		return err
	}

	certBlock, _ := pem.Decode(certPEM)
	if certBlock == nil || certBlock.Type != "CERTIFICATE" {
		return errors.New("proxy: invalid ca.crt PEM")
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return fmt.Errorf("parse ca.crt: %w", err)
	}
	if !cert.IsCA || !cert.BasicConstraintsValid || time.Now().Add(leafRefreshMargin).After(cert.NotAfter) {
		return errors.New("proxy: ca.crt is not a valid active CA")
	}

	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil {
		return errors.New("proxy: invalid ca.key PEM")
	}
	rsaKey, err := parseRSAPrivateKey(keyBlock.Bytes)
	if err != nil {
		return fmt.Errorf("parse ca.key: %w", err)
	}
	if !rsaKey.PublicKey.Equal(cert.PublicKey) {
		return errors.New("proxy: ca.key does not match ca.crt")
	}

	m.setCAStateLocked(cert, rsaKey, certPEM)
	return nil
}

func (m *CAManager) generateAndPersistCALocked() error {
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return fmt.Errorf("create CA directory: %w", err)
	}

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return fmt.Errorf("generate RSA-2048 CA key: %w", err)
	}

	serial, err := randomSerialNumber()
	if err != nil {
		return err
	}
	ski, err := subjectKeyID(&rsaKey.PublicKey)
	if err != nil {
		return err
	}

	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   RootCACommonName,
			Organization: []string{"GitDock"},
		},
		NotBefore:             now.Add(-24 * time.Hour),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		SubjectKeyId:          ski,
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &rsaKey.PublicKey, rsaKey)
	if err != nil {
		return fmt.Errorf("create Root CA certificate: %w", err)
	}
	cert, err := x509.ParseCertificate(derBytes)
	if err != nil {
		return fmt.Errorf("parse generated Root CA: %w", err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: derBytes})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey)})

	if err := writeFileAtomic(m.keyPath, keyPEM, 0o600); err != nil {
		return fmt.Errorf("write ca.key: %w", err)
	}
	if err := writeFileAtomic(m.certPath, certPEM, 0o644); err != nil {
		return fmt.Errorf("write ca.crt: %w", err)
	}

	m.setCAStateLocked(cert, rsaKey, certPEM)
	m.cache.Clear()
	return nil
}

func (m *CAManager) setCAStateLocked(cert *x509.Certificate, key *rsa.PrivateKey, certPEM []byte) {
	sum256 := sha256.Sum256(cert.Raw)
	sum1 := sha1.Sum(cert.Raw)

	m.caCert = cert
	m.caKey = key
	m.caCertPEM = append([]byte(nil), certPEM...)
	m.fingerprintSHA256 = strings.ToUpper(hex.EncodeToString(sum256[:]))
	m.fingerprintSHA1 = strings.ToUpper(hex.EncodeToString(sum1[:]))
}

func signLeafCert(host string, caCert *x509.Certificate, caKey *rsa.PrivateKey) (*tls.Certificate, error) {
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate ECDSA P-256 leaf key: %w", err)
	}

	serial, err := randomSerialNumber()
	if err != nil {
		return nil, err
	}
	ski, err := subjectKeyID(&leafKey.PublicKey)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   host,
			Organization: []string{"GitDock Proxy"},
		},
		NotBefore:             now.Add(-24 * time.Hour),
		NotAfter:              now.Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
		SubjectKeyId:          ski,
	}

	if ip := net.ParseIP(host); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	} else {
		tmpl.DNSNames = []string{host}
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		return nil, fmt.Errorf("sign leaf certificate for %s: %w", host, err)
	}
	leafCert, err := x509.ParseCertificate(derBytes)
	if err != nil {
		return nil, fmt.Errorf("parse signed leaf certificate for %s: %w", host, err)
	}

	return &tls.Certificate{
		Certificate: [][]byte{derBytes, caCert.Raw},
		PrivateKey:  leafKey,
		Leaf:        leafCert,
	}, nil
}

func parseRSAPrivateKey(der []byte) (*rsa.PrivateKey, error) {
	if key, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return key, nil
	}
	anyKey, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, err
	}
	rsaKey, ok := anyKey.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("proxy: private key is not RSA")
	}
	return rsaKey, nil
}

func randomSerialNumber() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	n, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, fmt.Errorf("generate certificate serial: %w", err)
	}
	if n.Sign() == 0 {
		n.SetInt64(1)
	}
	return n, nil
}

func subjectKeyID(pub crypto.PublicKey) ([]byte, error) {
	spki, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, fmt.Errorf("marshal public key: %w", err)
	}
	sum := sha256.Sum256(spki)
	return sum[:20], nil
}

func normalizeCertHost(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	return strings.ToLower(strings.TrimSpace(host))
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// parseDarwinSecurityCertOutput checks whether `security find-certificate -a -c ... -Z`
// stdout contains a matching SHA-256 or SHA-1 fingerprint.
func parseDarwinSecurityCertOutput(output, sha256Hex, sha1Hex string) bool {
	want256 := normalizeHexFingerprint(sha256Hex)
	want1 := normalizeHexFingerprint(sha1Hex)

	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "SHA-256 hash:"):
			got := normalizeHexFingerprint(strings.TrimPrefix(line, "SHA-256 hash:"))
			if want256 != "" && got == want256 {
				return true
			}
		case strings.HasPrefix(line, "SHA-1 hash:"):
			got := normalizeHexFingerprint(strings.TrimPrefix(line, "SHA-1 hash:"))
			if want1 != "" && got == want1 {
				return true
			}
		}
	}
	return false
}

// parseWindowsCertutilOutput checks whether `certutil -user -verifystore Root`
// output contains the CA's SHA-1 or SHA-256 thumbprint regardless of OS locale or hex spacing.
func parseWindowsCertutilOutput(output, sha256Hex, sha1Hex string) bool {
	want256 := normalizeHexFingerprint(sha256Hex)
	want1 := normalizeHexFingerprint(sha1Hex)
	if want256 == "" && want1 == "" {
		return false
	}

	for _, line := range strings.Split(output, "\n") {
		normalized := normalizeHexFingerprint(line)
		if want256 != "" && strings.Contains(normalized, want256) {
			return true
		}
		if want1 != "" && strings.Contains(normalized, want1) {
			return true
		}
	}
	return false
}

func normalizeHexFingerprint(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			if c >= 'a' && c <= 'f' {
				c -= 'a' - 'A'
			}
			b.WriteByte(c)
		}
	}
	return b.String()
}

// buildDarwinTrustAppleScript constructs an escaped AppleScript invocation that prompts
// for administrator privileges to add certPath as a trusted root in macOS System.keychain.
func buildDarwinTrustAppleScript(certPath string) (string, error) {
	if certPath == "" {
		return "", errors.New("proxy: certificate path must not be empty")
	}
	if strings.ContainsAny(certPath, "\x00\r\n") {
		return "", errors.New("proxy: certificate path contains invalid control characters")
	}

	shellQuotedPath := "'" + strings.ReplaceAll(certPath, "'", `'\''`) + "'"
	shellCmd := "security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain " + shellQuotedPath

	escaped := strings.ReplaceAll(shellCmd, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `do shell script "` + escaped + `" with administrator privileges`, nil
}
