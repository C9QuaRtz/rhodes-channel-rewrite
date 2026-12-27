package iosproxy

import (
	"crypto/x509"
	"testing"
)

func TestWitnessLeafOnlyParsesInControlMode(t *testing.T) {
	control, err := NewWitnessIdentity(true)
	if err != nil {
		t.Fatalf("control identity: %v", err)
	}
	if _, err := x509.ParseCertificate(control.leafDER); err != nil {
		t.Fatalf("control leaf must parse: %v", err)
	}

	witness, err := NewWitnessIdentity(false)
	if err != nil {
		t.Fatalf("witness identity: %v", err)
	}
	if len(witness.leafDER) == 0 || witness.leafDER[0] != 0x30 {
		t.Fatalf("witness leaf is not a DER SEQUENCE")
	}
	if _, err := x509.ParseCertificate(witness.leafDER); err == nil {
		t.Fatal("malformed witness leaf unexpectedly parsed as X.509")
	}
	if len(witness.leafDER) >= len(control.leafDER) {
		t.Fatalf("witness leaf should be shorter: %d >= %d", len(witness.leafDER), len(control.leafDER))
	}
}

func TestWitnessIdentityIsRandom(t *testing.T) {
	first, err := NewWitnessIdentity(false)
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewWitnessIdentity(false)
	if err != nil {
		t.Fatal(err)
	}
	if string(first.leafDER) == string(second.leafDER) {
		t.Fatal("two witness identities reused the same certificate material")
	}
}

func TestCompactTBSCertificateRejectsGarbage(t *testing.T) {
	if _, err := compactTBSCertificate([]byte{0x30, 0x01, 0x00}); err == nil {
		t.Fatal("invalid TBSCertificate should fail")
	}
	if _, err := compactTBSCertificate(nil); err == nil {
		t.Fatal("nil certificate should fail")
	}
}
