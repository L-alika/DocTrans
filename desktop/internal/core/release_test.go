package core

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Test keys are generated in-memory per test run; no private key is
// ever written to the repository or disk by these tests.

func testKeyPair(t *testing.T) (priv, pub string) {
	t.Helper()
	priv, pub, err := GenerateLicenseKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	return priv, pub
}

func TestLicenseIssueVerifyAndTamper(t *testing.T) {
	priv, pub := testKeyPair(t)
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	code, err := IssueLicenseCode("aa:bb:cc:dd:ee:ff", 365, nil, priv, now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(code, "V2.") {
		t.Fatalf("code = %s", code)
	}
	info, err := verifyLicenseCode(code, pub)
	if err != nil {
		t.Fatal(err)
	}
	if info.MacAddress != "AA-BB-CC-DD-EE-FF" || info.Version != 2 ||
		info.ExpireDate != now.Add(365*24*time.Hour).UnixMilli() {
		t.Fatalf("info = %+v", info)
	}
	// Signature must be ASN.1 DER, like Java SHA256withECDSA.
	parts := strings.Split(code[3:], ".")
	sig, err := decodeRawURL(parts[1])
	if err != nil || !derSignatureValid(sig) {
		t.Fatalf("signature not DER: %v", err)
	}
	// Tampered payload (extend expiry) must be rejected.
	payload, _ := decodeRawURL(parts[0])
	var forged LicenseInfo
	if err := json.Unmarshal(payload, &forged); err != nil {
		t.Fatal(err)
	}
	forged.ExpireDate = 0
	forgedPayload, _ := json.Marshal(forged)
	tampered := "V2." + encodeRawURL(forgedPayload) + "." + parts[1]
	if _, err := verifyLicenseCode(tampered, pub); err == nil {
		t.Fatal("tampered payload accepted")
	}
	// Tampered signature must be rejected.
	badSig := []byte(parts[1])
	if badSig[0] == 'A' {
		badSig[0] = 'B'
	} else {
		badSig[0] = 'A'
	}
	if _, err := verifyLicenseCode("V2."+parts[0]+"."+string(badSig), pub); err == nil {
		t.Fatal("tampered signature accepted")
	}
	// Wrong public key must be rejected.
	_, otherPub := testKeyPair(t)
	if _, err := verifyLicenseCode(code, otherPub); err == nil {
		t.Fatal("code accepted under wrong key")
	}
	// Legacy AES-style code (no V2 prefix) is refused, not verified.
	if _, err := verifyLicenseCode("aGVsbG8td29ybGQ", pub); err == nil ||
		!strings.Contains(err.Error(), "旧版授权码已停用") {
		t.Fatalf("legacy code error = %v", err)
	}
	// Pasted whitespace is tolerated (legacy behaviour).
	spaced := "  " + code[:40] + "\n" + code[40:] + "  "
	if _, err := verifyLicenseCode(spaced, pub); err != nil {
		t.Fatalf("spaced code rejected: %v", err)
	}
}

func decodeRawURL(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(s)
}

func encodeRawURL(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

func TestLegacyPayloadCompatibility(t *testing.T) {
	// Byte-for-byte the payload the Java generator signs:
	// {"macAddress":"...","bindDate":...,"expireDate":...,"version":2}
	priv, pub := testKeyPair(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	code, err := IssueLicenseCode("02-00-00-00-00-01", 0, nil, priv, now)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := decodeRawURL(strings.Split(code[3:], ".")[0])
	if err != nil {
		t.Fatal(err)
	}
	want := `{"macAddress":"02-00-00-00-00-01","bindDate":1767225600000,"expireDate":0,"version":2}`
	if string(payload) != want {
		t.Fatalf("payload = %s\nwant    %s", payload, want)
	}
	if _, err := verifyLicenseCode(code, pub); err != nil {
		t.Fatal(err)
	}
}

func TestMachineCodeStabilityAndPrivacy(t *testing.T) {
	a := sortMacs([]string{"BB-BB-BB-BB-BB-BB", "AA-AA-AA-AA-AA-AA", "00-50-56-11-22-33"})
	b := sortMacs([]string{"00-50-56-11-22-33", "aa-aa-aa-aa-aa-aa", "BB:BB:BB:BB:BB:BB"})
	if strings.Join(a, ",") != strings.Join(b, ",") {
		t.Fatalf("order unstable: %v vs %v", a, b)
	}
	if a[0] != "AA-AA-AA-AA-AA-AA" || a[2] != "00-50-56-11-22-33" {
		t.Fatalf("physical-first ordering broken: %v", a)
	}
	code := machineCodeFor(a[0])
	if !machineCodePattern.MatchString(code) {
		t.Fatalf("machine code = %s", code)
	}
	if strings.Contains(code, "AA") && len(code) < 20 {
		t.Fatalf("machine code leaks MAC: %s", code)
	}
	if machineCodeFor("aa:aa:aa:aa:aa:aa") != code {
		t.Fatal("machine code not normalization-stable")
	}
	// Binding matches: legacy MAC on any NIC, machine code of any NIC.
	dir := t.TempDir()
	if !machineMatches("BB-BB-BB-BB-BB-BB", dir, a) {
		t.Fatal("legacy MAC on secondary NIC should match")
	}
	if !machineMatches(machineCodeFor("BB-BB-BB-BB-BB-BB"), dir, a) {
		t.Fatal("machine code of secondary NIC should match")
	}
	if machineMatches("CC-CC-CC-CC-CC-CC", dir, a) {
		t.Fatal("foreign MAC matched")
	}
	// No-NIC fallback is persistent.
	code1, mac1 := machineIdentity(dir, nil)
	code2, _ := machineIdentity(dir, nil)
	if code1 != code2 || mac1 != "" || !machineCodePattern.MatchString(code1) {
		t.Fatalf("seed identity unstable: %s %s", code1, code2)
	}
	if !machineMatches(code1, dir, nil) {
		t.Fatal("seed machine code should match itself")
	}
}

func TestLicenseStatusLifecycle(t *testing.T) {
	priv, pub := testKeyPair(t)
	dir := t.TempDir()
	macs := []string{"AA-BB-CC-DD-EE-FF"}
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	env := licenseEnv{dataDir: dir, macs: macs, publicKey: pub, now: now}

	// Fresh install: trial, unrestricted.
	st := env.status()
	if st.State != "trial" || st.Restricted || st.TrialDaysLeft != TrialDays {
		t.Fatalf("trial status = %+v", st)
	}
	// Trial expiry restricts conversions but status still readable.
	envLater := env
	envLater.now = now.Add((TrialDays + 1) * 24 * time.Hour)
	st = envLater.status()
	if st.State != "unlicensed" || !st.Restricted || st.HasFeature("convert") {
		t.Fatalf("expired trial status = %+v", st)
	}
	// Clock rollback does not resurrect the trial.
	st = env.status()
	if st.TrialDaysLeft != 0 || !st.Restricted {
		t.Fatalf("rollback extended trial: %+v", st)
	}
	// Activate a machine-code-bound license with limited features.
	code, err := IssueLicenseCode(machineCodeFor(macs[0]), 90, []string{"convert"}, priv, now)
	if err != nil {
		t.Fatal(err)
	}
	st, err = envLater.activate(code)
	if err != nil {
		t.Fatal(err)
	}
	if st.State != "licensed" || st.Restricted || !st.HasFeature("convert") || st.HasFeature("ocr") {
		t.Fatalf("licensed status = %+v", st)
	}
	if _, err := os.Stat(filepath.Join(dir, "license.dat")); err != nil {
		t.Fatal(err)
	}
	// Wrong-machine and expired codes are refused at activation.
	foreign, _ := IssueLicenseCode("11-22-33-44-55-66", 90, nil, priv, now)
	if _, err := env.activate(foreign); err == nil {
		t.Fatal("foreign code activated")
	}
	expired, _ := IssueLicenseCode(macs[0], 1, nil, priv, now.Add(-48*time.Hour))
	if _, err := env.activate(expired); err == nil {
		t.Fatal("expired code activated")
	}
	// Stored license expiring later flips to expired+restricted
	// (trial already consumed).
	envMuchLater := env
	envMuchLater.now = now.Add(120 * 24 * time.Hour)
	st = envMuchLater.status()
	if st.State != "expired" || !st.Restricted {
		t.Fatalf("expired license status = %+v", st)
	}
}

func TestPlaceholderKeyNeverRestricts(t *testing.T) {
	dir := t.TempDir()
	env := licenseEnv{dataDir: dir, macs: []string{"AA-BB-CC-DD-EE-FF"},
		publicKey: "", now: time.Now()}
	st := env.status()
	if st.State != "no-key" || st.Restricted || !st.HasFeature("ocr") {
		t.Fatalf("placeholder status = %+v", st)
	}
	if _, err := env.activate("V2.x.y"); err == nil {
		t.Fatal("activation should explain missing formal key")
	}
	// Even long after first run, placeholder builds stay usable.
	env.now = env.now.Add(365 * 24 * time.Hour)
	if st := env.status(); st.Restricted {
		t.Fatalf("placeholder build restricted: %+v", st)
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.4.0", "1.3.9", 1},
		{"1.3.0", "1.3.0", 0},
		{"v1.3.0", "1.3.0", 0},
		{"1.4.0-dev", "1.4.0", -1},
		{"1.4.0", "1.4.0-dev", 1},
		{"2.0.0-alpha", "2.0.0-alpha.1", -1},
		{"2.0.0-alpha.1", "2.0.0-alpha.beta", -1},
		{"2.0.0-beta", "2.0.0-beta.2", -1},
		{"2.0.0-beta.2", "2.0.0-beta.11", -1},
		{"2.0.0-rc.1", "2.0.0", -1},
		{"1.10.0", "1.9.0", 1},
		{"1.4", "1.4.0", 0},
		{"1.4.0+build5", "1.4.0", 0},
	}
	for _, c := range cases {
		got, err := CompareVersions(c.a, c.b)
		if err != nil || got != c.want {
			t.Errorf("CompareVersions(%s,%s) = %d,%v want %d", c.a, c.b, got, err, c.want)
		}
	}
	for _, bad := range []string{"", "x.y.z", "1..2", "01.2.3", "1.2.3.4"} {
		if _, err := CompareVersions(bad, "1.0.0"); err == nil {
			t.Errorf("CompareVersions(%q) should fail", bad)
		}
	}
}

func TestCheckAndDownloadUpdate(t *testing.T) {
	installer := []byte("fake installer bytes")
	sum := sha256.Sum256(installer)
	manifest := UpdateManifest{
		Version: "1.4.0", SHA256: hex.EncodeToString(sum[:]),
		Notes: "新版说明", PublishedAt: "2027-01-01",
	}
	var server *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/update.json", func(w http.ResponseWriter, r *http.Request) {
		m := manifest
		m.URL = server.URL + "/DocTrans-Setup-1.4.0.exe"
		_ = json.NewEncoder(w).Encode(m)
	})
	mux.HandleFunc("/DocTrans-Setup-1.4.0.exe", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(installer)
	})
	server = httptest.NewServer(mux)
	defer server.Close()

	// No source configured: clear message, no error, no update.
	info, err := CheckUpdate(context.Background(), "", "1.3.0")
	if err != nil || info.HasUpdate || !strings.Contains(info.Message, "未配置更新源") {
		t.Fatalf("unconfigured check = %+v, %v", info, err)
	}
	// Plain HTTP to a non-loopback host is refused.
	if _, err := CheckUpdate(context.Background(), "http://example.com/update.json", "1.3.0"); err == nil {
		t.Fatal("http update source accepted")
	}
	info, err = CheckUpdate(context.Background(), server.URL+"/update.json", "1.3.0")
	if err != nil || !info.HasUpdate || info.LatestVersion != "1.4.0" {
		t.Fatalf("check = %+v, %v", info, err)
	}
	// Same version: no update offered.
	info, err = CheckUpdate(context.Background(), server.URL+"/update.json", "1.4.0")
	if err != nil || info.HasUpdate {
		t.Fatalf("same-version check = %+v, %v", info, err)
	}
	// Download verifies SHA256 and keeps the file.
	info, _ = CheckUpdate(context.Background(), server.URL+"/update.json", "1.3.0")
	dest := t.TempDir()
	path, err := DownloadUpdate(context.Background(), info, dest)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != string(installer) || filepath.Base(path) != "DocTrans-Setup-1.4.0.exe" {
		t.Fatalf("downloaded %s: %q", path, got)
	}
	// Checksum mismatch: file removed, error reported.
	bad := info
	bad.SHA256 = strings.Repeat("0", 64)
	if _, err := DownloadUpdate(context.Background(), bad, dest); err == nil {
		t.Fatal("checksum mismatch accepted")
	}
	entries, _ := os.ReadDir(dest)
	if len(entries) != 1 {
		t.Fatalf("partial download left behind: %v", entries)
	}
	// Unreachable source: error, current version unaffected.
	if _, err := CheckUpdate(context.Background(), "https://127.0.0.1:1/update.json", "1.3.0"); err == nil {
		t.Fatal("unreachable source should error")
	}
}

func TestMigrateLegacyNoOverwrite(t *testing.T) {
	legacy := t.TempDir()
	data := t.TempDir()
	write := func(root, rel, content string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(legacy, "license/license.dat", "V2.legacy-code")
	write(legacy, "config/metadata-templates.json", `[{"id":"t1"}]`)
	write(legacy, "database/doc-metadata.json", `[{"docId":"d1"}]`)
	write(legacy, "config/electron.json", `{"theme":"dark"}`)
	write(legacy, "storage/blob.bin", "blob")
	// Existing Go data must not be overwritten.
	write(data, "doc-metadata.json", `[{"docId":"new"}]`)

	// Dry run copies nothing.
	report, err := MigrateLegacyData(legacy, data, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(data, "license.dat")); !os.IsNotExist(err) {
		t.Fatal("dry run wrote files")
	}
	if report.Copied == 0 || report.Skipped != 1 {
		t.Fatalf("dry report = %+v", report)
	}
	// Real run.
	report, err = MigrateLegacyData(legacy, data, false)
	if err != nil {
		t.Fatal(err)
	}
	if report.Errors != 0 || report.Skipped != 1 {
		t.Fatalf("report = %+v", report)
	}
	for rel, want := range map[string]string{
		"license.dat":                           "V2.legacy-code",
		"metadata-templates.json":               `[{"id":"t1"}]`,
		"doc-metadata.json":                     `[{"docId":"new"}]`, // not overwritten
		"legacy-config/electron.json":           `{"theme":"dark"}`,
		"legacy-config/metadata-templates.json": `[{"id":"t1"}]`,
		"legacy-storage/blob.bin":               "blob",
	} {
		got, err := os.ReadFile(filepath.Join(data, filepath.FromSlash(rel)))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", rel, got, err, want)
		}
	}
	// Legacy source untouched; second run is all skips.
	if got, _ := os.ReadFile(filepath.Join(legacy, "license", "license.dat")); string(got) != "V2.legacy-code" {
		t.Fatal("legacy source modified")
	}
	report, err = MigrateLegacyData(legacy, data, false)
	if err != nil || report.Copied != 0 || report.Errors != 0 {
		t.Fatalf("second run = %+v, %v", report, err)
	}
	// Empty / wrong directory reports clearly.
	empty := t.TempDir()
	report, err = MigrateLegacyData(empty, data, false)
	if err != nil || len(report.Entries) != 0 || !strings.Contains(report.Message, "没有可迁移") {
		t.Fatalf("empty migration = %+v, %v", report, err)
	}
	if _, err := MigrateLegacyData(filepath.Join(empty, "nope"), data, false); err == nil {
		t.Fatal("missing source should error")
	}
	if _, err := MigrateLegacyData(data, data, false); err == nil {
		t.Fatal("same-dir migration should error")
	}
}

// Stage 11 legacy-identifier cleanup: only the DOCTRANS_* variable
// overrides the built-in public key; the old PDFUTIL_* name must
// not be read by the Go edition anymore.
func TestConfiguredPublicKeyEnvOverride(t *testing.T) {
	_, pub := testKeyPair(t)
	t.Setenv("PDFUTIL_LICENSE_PUBLIC_KEY", pub)
	if got := configuredPublicKey(); got == pub {
		t.Fatal("legacy PDFUTIL_LICENSE_PUBLIC_KEY must be ignored")
	}
	t.Setenv("DOCTRANS_LICENSE_PUBLIC_KEY", "  "+pub+"  ")
	if got := configuredPublicKey(); got != pub {
		t.Fatalf("DOCTRANS_LICENSE_PUBLIC_KEY override = %q", got)
	}
}
