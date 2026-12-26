package certgen

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

const testHost = "example.invalid"

func TestEnsureCreatesValidChainAndReusesMaterial(t *testing.T) {
	dir := t.TempDir()
	first, err := Ensure(dir, testHost)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}$`).MatchString(first.CASubjectHash) {
		t.Fatalf("unexpected subject hash %q", first.CASubjectHash)
	}
	if !regexp.MustCompile(`^[0-9A-F]{64}$`).MatchString(first.CASHA256) {
		t.Fatalf("unexpected CA SHA-256 %q", first.CASHA256)
	}

	ca := readCert(t, filepath.Join(dir, caCertFile))
	leaf := readCert(t, filepath.Join(dir, serverCertFile))
	if !ca.IsCA || !ca.BasicConstraintsValid || ca.KeyUsage&x509.KeyUsageCertSign == 0 {
		t.Fatalf("CA constraints are invalid: %+v", ca)
	}
	if leaf.IsCA || leaf.KeyUsage&x509.KeyUsageDigitalSignature == 0 {
		t.Fatalf("leaf constraints are invalid: %+v", leaf)
	}
	if err := leaf.VerifyHostname(testHost); err != nil {
		t.Fatalf("leaf hostname mismatch: %v", err)
	}
	if err := leaf.CheckSignatureFrom(ca); err != nil {
		t.Fatalf("leaf is not signed by CA: %v", err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	if _, err := leaf.Verify(x509.VerifyOptions{
		DNSName:     testHost,
		Roots:       roots,
		CurrentTime: time.Now(),
		KeyUsages:   []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}); err != nil {
		t.Fatalf("leaf verification failed: %v", err)
	}
	validity := leaf.NotAfter.Sub(leaf.NotBefore)
	if validity != LeafValidity {
		t.Fatalf("leaf validity = %s, want %s", validity, LeafValidity)
	}
	if validity > 200*24*time.Hour {
		t.Fatalf("leaf validity exceeds 200-day browser limit: %s", validity)
	}
	if _, err := LoadCertificate(dir, testHost); err != nil {
		t.Fatalf("LoadCertificate: %v", err)
	}

	caBefore, _ := os.ReadFile(filepath.Join(dir, caCertFile))
	leafBefore, _ := os.ReadFile(filepath.Join(dir, serverCertFile))
	second, err := Ensure(dir, testHost)
	if err != nil {
		t.Fatalf("second Ensure: %v", err)
	}
	if second.CASHA256 != first.CASHA256 || second.CASubjectHash != first.CASubjectHash {
		t.Fatalf("CA changed on repeated Ensure")
	}
	caAfter, _ := os.ReadFile(filepath.Join(dir, caCertFile))
	leafAfter, _ := os.ReadFile(filepath.Join(dir, serverCertFile))
	if !bytes.Equal(caBefore, caAfter) || !bytes.Equal(leafBefore, leafAfter) {
		t.Fatal("valid certificate files were unexpectedly replaced")
	}
}

func TestEnsureIsUniquePerDirectoryAndRenewsForNewHost(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	a, err := Ensure(dirA, testHost)
	if err != nil {
		t.Fatalf("Ensure A: %v", err)
	}
	b, err := Ensure(dirB, testHost)
	if err != nil {
		t.Fatalf("Ensure B: %v", err)
	}
	if a.CASHA256 == b.CASHA256 {
		t.Fatal("separate installations generated the same CA")
	}

	if err := os.Remove(filepath.Join(dirA, serverCertFile)); err != nil {
		t.Fatal(err)
	}
	renewed, err := Ensure(dirA, testHost)
	if err != nil {
		t.Fatalf("renew leaf: %v", err)
	}
	if renewed.CASHA256 != a.CASHA256 {
		t.Fatal("renewing the leaf unexpectedly replaced the CA")
	}
	otherHost := "other.example.invalid"
	other, err := Ensure(dirA, otherHost)
	if err != nil {
		t.Fatalf("Ensure for other host: %v", err)
	}
	if other.CASHA256 != a.CASHA256 {
		t.Fatal("changing host unexpectedly replaced the CA")
	}
	if _, err := LoadCertificate(dirA, testHost); err == nil {
		t.Fatal("old hostname should no longer be covered after leaf rotation")
	}
	if _, err := LoadCertificate(dirA, otherHost); err != nil {
		t.Fatalf("new hostname should be covered: %v", err)
	}
}

func readCert(t *testing.T, path string) *x509.Certificate {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		t.Fatalf("%s is not a certificate PEM", path)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func TestMetadataFileContainsSubjectHash(t *testing.T) {
	dir := t.TempDir()
	meta, err := Ensure(dir, testHost)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, subjectHashFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(raw)) != meta.CASubjectHash {
		t.Fatalf("subject hash file = %q, want %q", raw, meta.CASubjectHash)
	}
}
