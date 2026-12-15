package proxy

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCAManagerGenerateSignAndLRU(t *testing.T) {
	dir := t.TempDir()
	m, err := NewCAManager(dir)
	if err != nil {
		t.Fatalf("NewCAManager() error: %v", err)
	}

	preStatus := m.Status()
	if preStatus.Exists {
		t.Fatalf("expected Exists=false before EnsureCA, got true")
	}
	if preStatus.Trusted {
		t.Fatalf("expected Trusted=false before EnsureCA, got true")
	}
	if preStatus.CertPath != filepath.Join(dir, "ca.crt") {
		t.Fatalf("expected CertPath %q, got %q", filepath.Join(dir, "ca.crt"), preStatus.CertPath)
	}
	if preStatus.Platform != runtime.GOOS {
		t.Fatalf("expected Platform %q, got %q", runtime.GOOS, preStatus.Platform)
	}

	if err := m.EnsureCA(); err != nil {
		t.Fatalf("EnsureCA() error: %v", err)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, "ca.key"))
		if err != nil {
			t.Fatalf("Stat(ca.key) error: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("expected ca.key perm 0600, got %o", perm)
		}
	}

	pemBytes, err := m.CertPEM()
	if err != nil {
		t.Fatalf("CertPEM() error: %v", err)
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil || block.Type != "CERTIFICATE" {
		t.Fatalf("expected valid CERTIFICATE PEM block, got %v", block)
	}
	rootCert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("ParseCertificate() error: %v", err)
	}
	if rootCert.Subject.CommonName != "GitDock Proxy Root CA" {
		t.Fatalf("expected CN %q, got %q", "GitDock Proxy Root CA", rootCert.Subject.CommonName)
	}
	if !rootCert.IsCA || !rootCert.BasicConstraintsValid {
		t.Fatalf("expected IsCA=true and BasicConstraintsValid=true, got IsCA=%v BasicConstraintsValid=%v", rootCert.IsCA, rootCert.BasicConstraintsValid)
	}
	rsaPub, ok := rootCert.PublicKey.(*rsa.PublicKey)
	if !ok || rsaPub.N.BitLen() != 2048 {
		t.Fatalf("expected RSA-2048 public key, got %T", rootCert.PublicKey)
	}
	if rootCert.NotAfter.Sub(rootCert.NotBefore) < 9*365*24*time.Hour {
		t.Fatalf("expected ~10-year validity, got %v", rootCert.NotAfter.Sub(rootCert.NotBefore))
	}

	fp1 := m.FingerprintSHA256()
	if len(fp1) != 64 {
		t.Fatalf("expected 64-char SHA-256 hex fingerprint, got %q", fp1)
	}

	postStatus := m.Status()
	if !postStatus.Exists {
		t.Fatalf("expected Exists=true after EnsureCA")
	}
	if postStatus.CommonName != "GitDock Proxy Root CA" {
		t.Fatalf("expected Status.CommonName %q, got %q", "GitDock Proxy Root CA", postStatus.CommonName)
	}
	if postStatus.FingerprintSHA256 != fp1 {
		t.Fatalf("expected Status.FingerprintSHA256 %q, got %q", fp1, postStatus.FingerprintSHA256)
	}
	if postStatus.NotAfter <= time.Now().UnixMilli() {
		t.Fatalf("expected Status.NotAfter in future (ms), got %d", postStatus.NotAfter)
	}
	if postStatus.Platform != runtime.GOOS {
		t.Fatalf("expected Status.Platform %q, got %q", runtime.GOOS, postStatus.Platform)
	}

	// EnsureCA again and a fresh CAManager on the same directory should keep the same CA.
	if err := m.EnsureCA(); err != nil {
		t.Fatalf("second EnsureCA() error: %v", err)
	}
	mReloaded, err := NewCAManager(dir)
	if err != nil {
		t.Fatalf("reloaded NewCAManager() error: %v", err)
	}
	if err := mReloaded.EnsureCA(); err != nil {
		t.Fatalf("reloaded EnsureCA() error: %v", err)
	}
	if mReloaded.FingerprintSHA256() != fp1 {
		t.Fatalf("expected persisted CA fingerprint %q, got %q", fp1, mReloaded.FingerprintSHA256())
	}

	rootPool := x509.NewCertPool()
	rootPool.AddCert(rootCert)

	// Sign DNS host and verify chain + ECDSA P-256 key.
	dnsCert1, err := m.GetCertForHost("api.example.com")
	if err != nil {
		t.Fatalf("GetCertForHost(api.example.com) error: %v", err)
	}
	ecKey, ok := dnsCert1.PrivateKey.(*ecdsa.PrivateKey)
	if !ok || ecKey.Curve != elliptic.P256() {
		t.Fatalf("expected ECDSA P-256 leaf key, got %T", dnsCert1.PrivateKey)
	}
	leafDNS, err := x509.ParseCertificate(dnsCert1.Certificate[0])
	if err != nil {
		t.Fatalf("ParseCertificate(leafDNS) error: %v", err)
	}
	if _, err := leafDNS.Verify(x509.VerifyOptions{Roots: rootPool, DNSName: "api.example.com"}); err != nil {
		t.Fatalf("Verify(api.example.com) failed: %v", err)
	}
	if len(leafDNS.IPAddresses) != 0 {
		t.Fatalf("expected no IP SANs for DNS host, got %v", leafDNS.IPAddresses)
	}
	if validity := leafDNS.NotAfter.Sub(leafDNS.NotBefore); validity < 364*24*time.Hour || validity > 367*24*time.Hour {
		t.Fatalf("expected ~365-day leaf validity, got %v", validity)
	}

	// Sign IPv4 and IPv6 hosts (including port stripping).
	ipCert, err := m.GetCertForHost("127.0.0.1")
	if err != nil {
		t.Fatalf("GetCertForHost(127.0.0.1) error: %v", err)
	}
	leafIP, err := x509.ParseCertificate(ipCert.Certificate[0])
	if err != nil {
		t.Fatalf("ParseCertificate(leafIP) error: %v", err)
	}
	if _, err := leafIP.Verify(x509.VerifyOptions{Roots: rootPool, DNSName: "127.0.0.1"}); err != nil {
		t.Fatalf("Verify(127.0.0.1) failed: %v", err)
	}
	if len(leafIP.DNSNames) != 0 {
		t.Fatalf("expected no DNS SANs for IP host, got %v", leafIP.DNSNames)
	}

	ipv6Cert, err := m.GetCertForHost("[::1]:8443")
	if err != nil {
		t.Fatalf("GetCertForHost([::1]:8443) error: %v", err)
	}
	leafIPv6, err := x509.ParseCertificate(ipv6Cert.Certificate[0])
	if err != nil {
		t.Fatalf("ParseCertificate(leafIPv6) error: %v", err)
	}
	if _, err := leafIPv6.Verify(x509.VerifyOptions{Roots: rootPool, DNSName: "::1"}); err != nil {
		t.Fatalf("Verify(::1) failed: %v", err)
	}

	// Second call for same host (and with port / mixed case) should hit LRU cache and return the exact pointer.
	dnsCert2, err := m.GetCertForHost("api.example.com")
	if err != nil {
		t.Fatalf("second GetCertForHost(api.example.com) error: %v", err)
	}
	if dnsCert1 != dnsCert2 {
		t.Fatalf("expected LRU cache hit to return identical *tls.Certificate pointer")
	}
	dnsCert3, err := m.GetCertForHost("API.Example.COM:443")
	if err != nil {
		t.Fatalf("GetCertForHost(API.Example.COM:443) error: %v", err)
	}
	if dnsCert1 != dnsCert3 {
		t.Fatalf("expected normalized host with port to hit LRU cache")
	}

	// RegenerateCA should change fingerprint, clear LRU cache, and sign with the new CA.
	if err := m.RegenerateCA(); err != nil {
		t.Fatalf("RegenerateCA() error: %v", err)
	}
	fp2 := m.FingerprintSHA256()
	if fp2 == "" || fp2 == fp1 {
		t.Fatalf("expected new fingerprint after RegenerateCA, old=%q new=%q", fp1, fp2)
	}

	dnsCertAfterRegen, err := m.GetCertForHost("api.example.com")
	if err != nil {
		t.Fatalf("GetCertForHost after RegenerateCA error: %v", err)
	}
	if dnsCertAfterRegen == dnsCert1 {
		t.Fatalf("expected LRU cache to be cleared on RegenerateCA")
	}

	newPEM, err := m.CertPEM()
	if err != nil {
		t.Fatalf("CertPEM() after RegenerateCA error: %v", err)
	}
	newBlock, _ := pem.Decode(newPEM)
	newRootCert, err := x509.ParseCertificate(newBlock.Bytes)
	if err != nil {
		t.Fatalf("ParseCertificate(newRootCert) error: %v", err)
	}
	newPool := x509.NewCertPool()
	newPool.AddCert(newRootCert)

	leafAfterRegen, err := x509.ParseCertificate(dnsCertAfterRegen.Certificate[0])
	if err != nil {
		t.Fatalf("ParseCertificate(leafAfterRegen) error: %v", err)
	}
	if _, err := leafAfterRegen.Verify(x509.VerifyOptions{Roots: newPool, DNSName: "api.example.com"}); err != nil {
		t.Fatalf("expected new leaf to verify against regenerated root pool: %v", err)
	}
	if _, err := leafAfterRegen.Verify(x509.VerifyOptions{Roots: rootPool, DNSName: "api.example.com"}); err == nil {
		t.Fatalf("expected new leaf NOT to verify against old root pool")
	}
}

func TestCAManagerLRUEvictionAndConcurrency(t *testing.T) {
	dir := t.TempDir()
	m, err := NewCAManager(dir)
	if err != nil {
		t.Fatalf("NewCAManager() error: %v", err)
	}
	if err := m.EnsureCA(); err != nil {
		t.Fatalf("EnsureCA() error: %v", err)
	}

	firstCert, err := m.GetCertForHost("host-0.example.com")
	if err != nil {
		t.Fatalf("GetCertForHost(host-0) error: %v", err)
	}
	secondCert, err := m.GetCertForHost("host-1.example.com")
	if err != nil {
		t.Fatalf("GetCertForHost(host-1) error: %v", err)
	}

	for i := 2; i < defaultLeafCacheSize; i++ {
		if _, err := m.GetCertForHost(fmt.Sprintf("host-%d.example.com", i)); err != nil {
			t.Fatalf("GetCertForHost(host-%d) error: %v", i, err)
		}
	}

	// Touch host-0 so host-1 becomes the least recently used entry.
	touchedFirst, err := m.GetCertForHost("host-0.example.com")
	if err != nil {
		t.Fatalf("touch host-0 error: %v", err)
	}
	if touchedFirst != firstCert {
		t.Fatalf("expected host-0 to still be cached")
	}

	// Inserting the 1025th distinct host should evict host-1.
	if _, err := m.GetCertForHost("host-overflow.example.com"); err != nil {
		t.Fatalf("GetCertForHost(overflow) error: %v", err)
	}

	stillCachedFirst, err := m.GetCertForHost("host-0.example.com")
	if err != nil {
		t.Fatalf("re-fetch host-0 error: %v", err)
	}
	if stillCachedFirst != firstCert {
		t.Fatalf("expected host-0 to remain cached after LRU touch")
	}

	evictedSecond, err := m.GetCertForHost("host-1.example.com")
	if err != nil {
		t.Fatalf("re-fetch host-1 error: %v", err)
	}
	if evictedSecond == secondCert {
		t.Fatalf("expected host-1 to be evicted and re-signed with a new pointer")
	}

	// Concurrent signing stress under -race.
	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				host := fmt.Sprintf("concurrent-%d.example.com", (id+j)%8)
				cert, err := m.GetCertForHost(host)
				if err != nil {
					errs <- err
					return
				}
				if cert == nil || len(cert.Certificate) == 0 {
					errs <- fmt.Errorf("empty certificate for %s", host)
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent GetCertForHost error: %v", err)
	}
}

func TestCAManagerExportToAndValidation(t *testing.T) {
	dir := t.TempDir()
	m, err := NewCAManager(dir)
	if err != nil {
		t.Fatalf("NewCAManager() error: %v", err)
	}

	if _, err := m.GetCertForHost(""); err == nil {
		t.Fatalf("expected error for empty host")
	}
	if err := m.ExportTo(""); err == nil {
		t.Fatalf("expected error for empty export path")
	}

	if err := m.EnsureCA(); err != nil {
		t.Fatalf("EnsureCA() error: %v", err)
	}

	exportPath := filepath.Join(t.TempDir(), "nested", "gitdock-ca.crt")
	if err := m.ExportTo(exportPath); err != nil {
		t.Fatalf("ExportTo() error: %v", err)
	}

	exported, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatalf("ReadFile(exported) error: %v", err)
	}
	wantPEM, err := m.CertPEM()
	if err != nil {
		t.Fatalf("CertPEM() error: %v", err)
	}
	if !bytes.Equal(exported, wantPEM) {
		t.Fatalf("exported PEM does not match CertPEM()")
	}
}

func TestPlatformTrustParsersAndAppleScriptEscaping(t *testing.T) {
	sha256Hex := "018E13F0772532CF809BD1B17281867283FC48C6E13BE9C69812854A490C1B05"
	sha1Hex := "17F3DE5E9F0F19E98EF61F32266E20C407AE30EE"

	darwinSample := `SHA-256 hash: 018E13F0772532CF809BD1B17281867283FC48C6E13BE9C69812854A490C1B05
SHA-1 hash: 17F3DE5E9F0F19E98EF61F32266E20C407AE30EE
keychain: "/Library/Keychains/System.keychain"`
	if !parseDarwinSecurityCertOutput(darwinSample, sha256Hex, sha1Hex) {
		t.Fatalf("expected darwin output with matching SHA-256/SHA-1 to match")
	}
	if !parseDarwinSecurityCertOutput("SHA-1 hash: 17f3de5e9f0f19e98ef61f32266e20c407ae30ee\n", "DEAD", sha1Hex) {
		t.Fatalf("expected darwin SHA-1 fallback match")
	}
	if parseDarwinSecurityCertOutput("", sha256Hex, sha1Hex) {
		t.Fatalf("expected empty darwin output not to match")
	}
	if parseDarwinSecurityCertOutput("SHA-256 hash: AAAA\nSHA-1 hash: BBBB\n", sha256Hex, sha1Hex) {
		t.Fatalf("expected non-matching darwin hashes not to match")
	}

	winSampleSpaced := "Cert Hash(sha1): 17 f3 de 5e 9f 0f 19 e9 8e f6 1f 32 26 6e 20 c4 07 ae 30 ee\r\n"
	winSampleZh := "证书哈希(sha1): 17F3DE5E9F0F19E98EF61F32266E20C407AE30EE\r\n"
	if !parseWindowsCertutilOutput(winSampleSpaced, sha256Hex, sha1Hex) {
		t.Fatalf("expected spaced Windows certutil SHA-1 output to match")
	}
	if !parseWindowsCertutilOutput(winSampleZh, sha256Hex, sha1Hex) {
		t.Fatalf("expected localized Chinese Windows certutil output to match")
	}
	if parseWindowsCertutilOutput("Cert Hash(sha1): 00 11 22 33\r\n", sha256Hex, sha1Hex) {
		t.Fatalf("expected unrelated Windows certutil output not to match")
	}

	script, err := buildDarwinTrustAppleScript(`/Users/alice/Library/Application Support/GitDock "test"'s/git 管理/ca.crt`)
	if err != nil {
		t.Fatalf("buildDarwinTrustAppleScript() error: %v", err)
	}
	if !strings.Contains(script, "with administrator privileges") {
		t.Fatalf("expected administrator privileges clause in AppleScript: %s", script)
	}
	if !strings.Contains(script, "security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain") {
		t.Fatalf("expected security add-trusted-cert command in AppleScript: %s", script)
	}
	if !strings.Contains(script, `\"test\"`) || !strings.Contains(script, `'\\''s`) || !strings.Contains(script, "git 管理") {
		t.Fatalf("expected properly escaped path in AppleScript, got: %s", script)
	}
}
