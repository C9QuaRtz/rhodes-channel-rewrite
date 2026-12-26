package certgen

import (
	"bytes"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	CACommonName    = "Rhodes Local Proxy CA"
	CAOrganization  = "Local Proxy"
	CAValidity      = 10 * 365 * 24 * time.Hour
	LeafValidity    = 180 * 24 * time.Hour
	renewBefore     = 14 * 24 * time.Hour
	caRenewBefore   = 30 * 24 * time.Hour
	clockSkew       = 5 * time.Minute
	caCertFile      = "ca.crt"
	caKeyFile       = "ca.key"
	serverCertFile  = "server.crt"
	serverKeyFile   = "server.key"
	metadataFile    = "cert-meta.json"
	subjectHashFile = "ca-subject-hash"
)

var hostPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?$`)

// Metadata describes the generated files and identifiers used by installers.
type Metadata struct {
	Host            string `json:"host"`
	CACertFile      string `json:"ca_cert"`
	CAKeyFile       string `json:"ca_key"`
	ServerCertFile  string `json:"server_cert"`
	ServerKeyFile   string `json:"server_key"`
	CASubjectHash   string `json:"ca_subject_hash"`
	CASHA256        string `json:"ca_sha256"`
	LeafNotBefore   string `json:"leaf_not_before"`
	LeafNotAfter    string `json:"leaf_not_after"`
	LeafValidityDay int    `json:"leaf_validity_days"`
}

// Ensure creates or reuses a per-installation CA and a valid leaf certificate.
func Ensure(dir, host string) (Metadata, error) {
	host, err := normalizeHost(host)
	if err != nil {
		return Metadata{}, err
	}
	if strings.TrimSpace(dir) == "" {
		return Metadata{}, errors.New("certificate directory is required")
	}
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Metadata{}, fmt.Errorf("create certificate directory: %w", err)
	}
	caCert, caKey, err := loadOrCreateCA(dir)
	if err != nil {
		return Metadata{}, err
	}
	leafCert, _, err := loadOrCreateLeaf(dir, host, caCert, caKey)
	if err != nil {
		return Metadata{}, err
	}

	meta := Metadata{
		Host:            host,
		CACertFile:      caCertFile,
		CAKeyFile:       caKeyFile,
		ServerCertFile:  serverCertFile,
		ServerKeyFile:   serverKeyFile,
		CASubjectHash:   SubjectHash(caCert),
		CASHA256:        strings.ToUpper(hex.EncodeToString(sumSHA256(caCert.Raw))),
		LeafNotBefore:   leafCert.NotBefore.UTC().Format(time.RFC3339),
		LeafNotAfter:    leafCert.NotAfter.UTC().Format(time.RFC3339),
		LeafValidityDay: int(LeafValidity / (24 * time.Hour)),
	}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return Metadata{}, fmt.Errorf("encode certificate metadata: %w", err)
	}
	data = append(data, '\n')
	if err := writeFileAtomic(filepath.Join(dir, metadataFile), data, 0o644); err != nil {
		return Metadata{}, err
	}
	if err := writeFileAtomic(filepath.Join(dir, subjectHashFile), []byte(meta.CASubjectHash+"\n"), 0o644); err != nil {
		return Metadata{}, err
	}
	return meta, nil
}

// LoadCertificate loads server.crt/server.key from dir and validates them for host.
func LoadCertificate(dir, host string) (tls.Certificate, error) {
	host, err := normalizeHost(host)
	if err != nil {
		return tls.Certificate{}, err
	}
	cert, err := tls.LoadX509KeyPair(
		filepath.Join(dir, serverCertFile),
		filepath.Join(dir, serverKeyFile),
	)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("load server key pair: %w", err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("parse leaf certificate: %w", err)
	}
	now := time.Now()
	if now.Before(leaf.NotBefore) {
		return tls.Certificate{}, fmt.Errorf("certificate is not valid before %s", leaf.NotBefore.UTC().Format(time.RFC3339))
	}
	if !now.Before(leaf.NotAfter) {
		return tls.Certificate{}, fmt.Errorf("certificate expired at %s", leaf.NotAfter.UTC().Format(time.RFC3339))
	}
	if err := leaf.VerifyHostname(host); err != nil {
		return tls.Certificate{}, fmt.Errorf("certificate does not cover %q: %w", host, err)
	}
	cert.Leaf = leaf
	return cert, nil
}

// SubjectHash returns the Android/OpenSSL subject_hash_old value (8 hex chars).
func SubjectHash(cert *x509.Certificate) string {
	sum := md5.Sum(cert.RawSubject)
	value := uint32(sum[0]) | uint32(sum[1])<<8 | uint32(sum[2])<<16 | uint32(sum[3])<<24
	return fmt.Sprintf("%08x", value)
}

func loadOrCreateCA(dir string) (*x509.Certificate, *rsa.PrivateKey, error) {
	certPath := filepath.Join(dir, caCertFile)
	keyPath := filepath.Join(dir, caKeyFile)
	if cert, key, err := loadCA(certPath, keyPath); err == nil {
		now := time.Now()
		if !now.Before(cert.NotBefore) && now.Add(caRenewBefore).Before(cert.NotAfter) {
			return cert, key, nil
		}
	}

	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		return nil, nil, fmt.Errorf("generate CA key: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, nil, err
	}
	subjectKeyID, err := publicKeyID(&key.PublicKey)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{Organization: []string{CAOrganization}, CommonName: CACommonName},
		NotBefore:             now.Add(-clockSkew),
		NotAfter:              now.Add(CAValidity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
		SubjectKeyId:          subjectKeyID,
		AuthorityKeyId:        subjectKeyID,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, fmt.Errorf("create CA certificate: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, fmt.Errorf("parse generated CA certificate: %w", err)
	}
	if err := writeCertificate(certPath, der); err != nil {
		return nil, nil, err
	}
	if err := writePrivateKey(keyPath, key); err != nil {
		return nil, nil, err
	}
	return cert, key, nil
}

func loadCA(certPath, keyPath string) (*x509.Certificate, *rsa.PrivateKey, error) {
	certBytes, err := os.ReadFile(certPath)
	if err != nil {
		return nil, nil, err
	}
	block, _ := pem.Decode(certBytes)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, nil, errors.New("invalid CA certificate PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, nil, err
	}
	if !cert.IsCA || !cert.BasicConstraintsValid || cert.KeyUsage&x509.KeyUsageCertSign == 0 {
		return nil, nil, errors.New("certificate is not a CA")
	}
	key, err := loadPrivateKey(keyPath)
	if err != nil {
		return nil, nil, err
	}
	if !publicKeysEqual(cert.PublicKey, &key.PublicKey) {
		return nil, nil, errors.New("CA private key does not match certificate")
	}
	return cert, key, nil
}

func loadOrCreateLeaf(dir, host string, caCert *x509.Certificate, caKey *rsa.PrivateKey) (*x509.Certificate, *rsa.PrivateKey, error) {
	certPath := filepath.Join(dir, serverCertFile)
	keyPath := filepath.Join(dir, serverKeyFile)
	if leaf, key, err := loadLeaf(certPath, keyPath, host, caCert); err == nil {
		now := time.Now()
		if !now.Before(leaf.NotBefore) && now.Add(renewBefore).Before(leaf.NotAfter) {
			return leaf, key, nil
		}
	}

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, nil, fmt.Errorf("generate server key: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return nil, nil, err
	}
	subjectKeyID, err := publicKeyID(&key.PublicKey)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	notBefore := now.Add(-clockSkew)
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: host},
		NotBefore:             notBefore,
		NotAfter:              notBefore.Add(LeafValidity),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
		DNSNames:              []string{host},
		SubjectKeyId:          subjectKeyID,
		AuthorityKeyId:        caCert.SubjectKeyId,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, caCert, &key.PublicKey, caKey)
	if err != nil {
		return nil, nil, fmt.Errorf("create server certificate: %w", err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, fmt.Errorf("parse generated server certificate: %w", err)
	}
	if err := writeCertificate(certPath, der); err != nil {
		return nil, nil, err
	}
	if err := writePrivateKey(keyPath, key); err != nil {
		return nil, nil, err
	}
	return leaf, key, nil
}

func loadLeaf(certPath, keyPath, host string, caCert *x509.Certificate) (*x509.Certificate, *rsa.PrivateKey, error) {
	certBytes, err := os.ReadFile(certPath)
	if err != nil {
		return nil, nil, err
	}
	block, _ := pem.Decode(certBytes)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, nil, errors.New("invalid server certificate PEM")
	}
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, nil, err
	}
	if leaf.IsCA {
		return nil, nil, errors.New("server certificate must not be a CA")
	}
	if err := leaf.VerifyHostname(host); err != nil {
		return nil, nil, err
	}
	if err := leaf.CheckSignatureFrom(caCert); err != nil {
		return nil, nil, err
	}
	key, err := loadPrivateKey(keyPath)
	if err != nil {
		return nil, nil, err
	}
	if !publicKeysEqual(leaf.PublicKey, &key.PublicKey) {
		return nil, nil, errors.New("server private key does not match certificate")
	}
	return leaf, key, nil
}

func loadPrivateKey(path string) (*rsa.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("invalid private key PEM")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rsaKey, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("private key is not RSA")
		}
		return rsaKey, nil
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	return nil, errors.New("unsupported private key format")
}

func writeCertificate(path string, der []byte) error {
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return writeFileAtomic(path, data, 0o644)
}

func writePrivateKey(path string, key *rsa.PrivateKey) error {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return fmt.Errorf("marshal private key: %w", err)
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	return writeFileAtomic(path, data, 0o600)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file for %s: %w", path, err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(perm); err != nil && !errors.Is(err, os.ErrInvalid) {
		cleanup()
		return fmt.Errorf("set permissions on %s: %w", path, err)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("sync %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close %s: %w", path, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(path)
		if err2 := os.Rename(tmpName, path); err2 != nil {
			_ = os.Remove(tmpName)
			return fmt.Errorf("replace %s: %w", path, err2)
		}
	}
	_ = os.Chmod(path, perm)
	return nil
}

func normalizeHost(host string) (string, error) {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if host == "" {
		return "", errors.New("host is required")
	}
	if strings.ContainsAny(host, "/\\ \t\r\n") {
		return "", fmt.Errorf("invalid host %q", host)
	}
	if ip := net.ParseIP(host); ip != nil {
		return host, nil
	}
	if !hostPattern.MatchString(host) || strings.Contains(host, "..") {
		return "", fmt.Errorf("invalid host %q", host)
	}
	return host, nil
}

func publicKeyID(pub any) ([]byte, error) {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, fmt.Errorf("marshal public key: %w", err)
	}
	sum := sha1.Sum(der)
	return append([]byte(nil), sum[:]...), nil
}

func publicKeysEqual(a, b any) bool {
	derA, err := x509.MarshalPKIXPublicKey(a)
	if err != nil {
		return false
	}
	derB, err := x509.MarshalPKIXPublicKey(b)
	if err != nil {
		return false
	}
	return bytes.Equal(derA, derB)
}

func randomSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, fmt.Errorf("generate serial number: %w", err)
	}
	if serial.Sign() == 0 {
		serial.SetInt64(1)
	}
	return serial, nil
}

func sumSHA256(data []byte) []byte {
	sum := sha256.Sum256(data)
	return sum[:]
}
