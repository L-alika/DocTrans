package core

// Stage 10: ECDSA licensing, compatible with the legacy Java/Electron
// edition.
//
// Legacy format (LicenseUtils.java / tools/license-generator):
//
//	V2.<base64url(payload)>.<base64url(signature)>
//
// payload is JSON {"macAddress":"AA-BB-...","bindDate":<ms>,
// "expireDate":<ms, 0 = permanent>,"version":2} and the signature is
// SHA256withECDSA (ASN.1 DER) over the payload bytes with a P-256 key.
// Codes issued by the legacy offline tool therefore verify here
// unchanged, as long as the same public key is configured. The legacy
// AES (V1) codes are NOT accepted: their key was published in the
// repository and is considered compromised (see docs/license-guide.md).
//
// New codes may additionally bind to a privacy-minimal machine code
// ("DT-XXXX-XXXX-XXXX-XXXX", a truncated hash of the primary MAC, so
// the raw MAC never has to leave the machine) and may carry a
// "features" list. Codes without "features" (all legacy codes) grant
// every feature.

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// AppVersion is the product version (semantic versioning, see
// docs/release-process.md). Release builds inject the real version:
//
//	go build -ldflags "-X doctrans/desktop/internal/core.AppVersion=1.4.0"
var AppVersion = "1.4.0-dev"

// LicensePublicKeyB64 is the built-in ECDSA P-256 public key
// (X.509 SubjectPublicKeyInfo, standard Base64, one line) used to
// verify license codes.
//
// >>> FORMAL KEY REPLACEMENT POINT <<<
// Before a formal release, replace the placeholder below with the
// public half of the issuer key pair (tools/license-issuer keygen
// writes license-public.txt), or inject it at build time without
// touching the source:
//
//	go build -ldflags "-X doctrans/desktop/internal/core.LicensePublicKeyB64=<public key>"
//
// The private key must never be committed, shipped, or pasted here;
// it stays offline with the issuer (docs/license-guide.md).
// While the placeholder is in place (or the environment override
// DOCTRANS_LICENSE_PUBLIC_KEY / PDFUTIL_LICENSE_PUBLIC_KEY is unset),
// no code can verify and NO feature restriction is applied, so
// development/test builds are never locked out.
var LicensePublicKeyB64 = "REPLACE_WITH_FORMAL_LICENSE_PUBLIC_KEY"

// TrialDays is the full-feature trial length from first run. After
// the trial, new conversions require a license; existing data
// (著录 records, full-text search, task history, outputs) stays fully
// accessible — data is never locked.
const TrialDays = 30

// AllFeatures is the feature set granted by legacy codes, trial mode,
// and unrestricted (no formal key) builds.
var AllFeatures = []string{"convert", "ocr", "ofd", "office", "archive", "tasks"}

// LicenseInfo is the signed payload. Field names/order match the
// legacy Java payload so old codes parse identically.
type LicenseInfo struct {
	MacAddress string   `json:"macAddress"` // MAC or DT- machine code
	BindDate   int64    `json:"bindDate"`   // unix millis
	ExpireDate int64    `json:"expireDate"` // unix millis, 0 = permanent
	Version    int      `json:"version"`
	Features   []string `json:"features,omitempty"` // new in Go edition
}

// LicenseStatus is what the UI shows and the restriction policy uses.
type LicenseStatus struct {
	State         string // licensed|trial|expired|unlicensed|invalid|no-key
	MachineCode   string // DT-XXXX-... send this to the issuer
	MacAddress    string // primary MAC, shown locally for legacy issuance
	Version       string // app version
	ExpiresAt     string // yyyy-mm-dd, "" = permanent / n/a
	DaysLeft      int    // license days left, -1 = permanent
	TrialDaysLeft int
	Features      []string
	Restricted    bool // true when new conversions need a license
	Message       string
}

var (
	macPattern         = regexp.MustCompile(`^([0-9A-Fa-f]{2}[:-]){5}([0-9A-Fa-f]{2})$`)
	machineCodePattern = regexp.MustCompile(`^DT(-[0-9A-Fa-f]{4}){4}$`)
)

// virtualMacPrefixes mirrors LicenseUtils.isVirtualMac.
var virtualMacPrefixes = []string{
	"00-50-56", "00-0C-29", "00-05-69", "00-03-FF", // VMware
	"08-00-27",             // VirtualBox
	"00-15-5D",             // Hyper-V
	"00-00-5E", "52-54-00", // generic virtual
}

func normalizeMac(mac string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(mac), ":", "-"))
}

func isVirtualMac(mac string) bool {
	for _, p := range virtualMacPrefixes {
		if strings.HasPrefix(mac, p) {
			return true
		}
	}
	return false
}

// sortMacs orders MACs deterministically (physical first, then
// lexicographic) so the primary MAC — and therefore the machine
// code — is stable across reboots, unlike OS enumeration order.
// Legacy codes bound to any present MAC still match (see
// machineMatches), so this does not break existing activations.
func sortMacs(macs []string) []string {
	seen := map[string]bool{}
	var physical, virtual []string
	for _, m := range macs {
		m = normalizeMac(m)
		if !macPattern.MatchString(m) || m == "00-00-00-00-00-00" || seen[m] {
			continue
		}
		seen[m] = true
		if isVirtualMac(m) {
			virtual = append(virtual, m)
		} else {
			physical = append(physical, m)
		}
	}
	sort.Strings(physical)
	sort.Strings(virtual)
	return append(physical, virtual...)
}

// systemMacs lists non-loopback interface MACs, physical first.
func systemMacs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var macs []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 || len(iface.HardwareAddr) != 6 {
			continue
		}
		macs = append(macs, iface.HardwareAddr.String())
	}
	return sortMacs(macs)
}

// machineCodeFor derives the privacy-minimal machine code from one
// MAC: only a truncated SHA-256 leaves the machine, never the MAC.
func machineCodeFor(mac string) string {
	sum := sha256.Sum256([]byte("doctrans-machine-v1|" + normalizeMac(mac)))
	h := strings.ToUpper(hex.EncodeToString(sum[:8]))
	return "DT-" + h[0:4] + "-" + h[4:8] + "-" + h[8:12] + "-" + h[12:16]
}

// persistentMachineSeed is the no-NIC fallback: a random ID stored in
// the data directory (0600), stable across runs. It identifies the
// installation, not the person, and contains no hardware data.
func persistentMachineSeed(dataDir string) string {
	path := filepath.Join(dataDir, "machine-id")
	if b, err := os.ReadFile(path); err == nil {
		if s := strings.TrimSpace(string(b)); len(s) >= 16 {
			return s
		}
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		host, _ := os.Hostname()
		return "host:" + host
	}
	seed := hex.EncodeToString(buf)
	_ = os.MkdirAll(dataDir, 0700)
	_ = os.WriteFile(path, []byte(seed+"\n"), 0600)
	return seed
}

func machineIdentity(dataDir string, macs []string) (code, primaryMac string) {
	if len(macs) > 0 {
		return machineCodeFor(macs[0]), macs[0]
	}
	sum := sha256.Sum256([]byte("doctrans-machine-v1|seed|" + persistentMachineSeed(dataDir)))
	h := strings.ToUpper(hex.EncodeToString(sum[:8]))
	return "DT-" + h[0:4] + "-" + h[4:8] + "-" + h[8:12] + "-" + h[12:16], ""
}

// machineMatches reports whether a payload binding matches this
// machine: a legacy MAC matches any present NIC (legacy behaviour);
// a DT- machine code matches the fingerprint of any present NIC (or
// the persistent seed when there is no NIC).
func machineMatches(binding, dataDir string, macs []string) bool {
	binding = strings.TrimSpace(binding)
	if macPattern.MatchString(binding) {
		for _, m := range macs {
			if normalizeMac(binding) == m {
				return true
			}
		}
		return false
	}
	if machineCodePattern.MatchString(binding) {
		code, _ := machineIdentity(dataDir, macs)
		if strings.EqualFold(binding, code) {
			return true
		}
		for _, m := range macs {
			if strings.EqualFold(binding, machineCodeFor(m)) {
				return true
			}
		}
	}
	return false
}

// configuredPublicKey resolves the verification key: environment
// override (same variables as the legacy edition) wins over the
// built-in value. Returns "" when only the placeholder is present.
func configuredPublicKey() string {
	for _, env := range []string{"DOCTRANS_LICENSE_PUBLIC_KEY", "PDFUTIL_LICENSE_PUBLIC_KEY"} {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			return v
		}
	}
	if LicensePublicKeyB64 == "" || strings.HasPrefix(LicensePublicKeyB64, "REPLACE_") {
		return ""
	}
	return LicensePublicKeyB64
}

func parsePublicKey(b64 string) (*ecdsa.PublicKey, error) {
	der, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(b64), ""))
	if err != nil {
		return nil, errors.New("授权公钥配置不正确，请联系管理员")
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, errors.New("授权公钥配置不正确，请联系管理员")
	}
	pub, ok := parsed.(*ecdsa.PublicKey)
	if !ok {
		return nil, errors.New("授权公钥配置不正确，请联系管理员")
	}
	return pub, nil
}

// verifyLicenseCode checks format and ECDSA signature exactly like
// the legacy verifier (SHA256withECDSA, DER signature, base64url
// without padding). It does not check expiry or machine binding.
func verifyLicenseCode(code, publicKeyB64 string) (LicenseInfo, error) {
	code = strings.Join(strings.Fields(code), "") // tolerate pasted whitespace
	if len(code) > 4096 {
		return LicenseInfo{}, errors.New("授权码无效或已损坏")
	}
	if len(code) <= 3 || !strings.EqualFold(code[:3], "V2.") {
		return LicenseInfo{}, errors.New("旧版授权码已停用，请联系管理员换发新版授权码")
	}
	parts := strings.Split(code[3:], ".")
	if len(parts) != 2 {
		return LicenseInfo{}, errors.New("授权码格式不正确")
	}
	if strings.TrimSpace(publicKeyB64) == "" {
		return LicenseInfo{}, errors.New("此安装包未配置授权公钥，请联系管理员更新安装包")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return LicenseInfo{}, errors.New("授权码无效或已损坏")
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return LicenseInfo{}, errors.New("授权码无效或已损坏")
	}
	pub, err := parsePublicKey(publicKeyB64)
	if err != nil {
		return LicenseInfo{}, err
	}
	digest := sha256.Sum256(payload)
	if !ecdsa.VerifyASN1(pub, digest[:], signature) {
		return LicenseInfo{}, errors.New("授权码签名无效")
	}
	var info LicenseInfo
	if err := json.Unmarshal(payload, &info); err != nil ||
		info.Version != 2 || info.BindDate <= 0 || info.ExpireDate < 0 ||
		(!macPattern.MatchString(info.MacAddress) && !machineCodePattern.MatchString(info.MacAddress)) {
		return LicenseInfo{}, errors.New("授权码载荷不正确")
	}
	return info, nil
}

// IssueLicenseCode signs a new code. It exists for the offline issuer
// tool and tests; the client ships no private key, so this cannot be
// abused without the issuer's key. binding is a MAC (legacy style)
// or a DT- machine code; days 0 = permanent; empty features = all.
func IssueLicenseCode(binding string, days int, features []string, privateKeyB64 string, now time.Time) (string, error) {
	binding = strings.TrimSpace(binding)
	if macPattern.MatchString(binding) {
		binding = normalizeMac(binding)
	} else if machineCodePattern.MatchString(binding) {
		binding = strings.ToUpper(binding)
	} else {
		return "", errors.New("机器码或 MAC 地址格式不正确")
	}
	if days < 0 {
		return "", errors.New("授权有效期不能为负数（0表示永久）")
	}
	der, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(privateKeyB64), ""))
	if err != nil {
		return "", errors.New("签发私钥格式不正确")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		// Also accept SEC1 EC keys (openssl ecparam output).
		if ecKey, sec1Err := x509.ParseECPrivateKey(der); sec1Err == nil {
			parsed = ecKey
		} else {
			return "", errors.New("签发私钥格式不正确")
		}
	}
	priv, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return "", errors.New("签发私钥不是 ECDSA 密钥")
	}
	info := LicenseInfo{
		MacAddress: binding,
		BindDate:   now.UnixMilli(),
		Version:    2,
		Features:   features,
	}
	if days > 0 {
		info.ExpireDate = now.Add(time.Duration(days) * 24 * time.Hour).UnixMilli()
	}
	payload, err := json.Marshal(info)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(payload)
	signature, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	return "V2." + enc.EncodeToString(payload) + "." + enc.EncodeToString(signature), nil
}

// GenerateLicenseKeyPair creates a P-256 issuer key pair in the
// legacy file formats (PKCS8 / X.509, standard Base64 one line).
// Used by the offline issuer tool; never call this in the client to
// mint a "formal" key at runtime.
func GenerateLicenseKeyPair() (privateB64, publicB64 string, err error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	privDer, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return "", "", err
	}
	pubDer, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(privDer),
		base64.StdEncoding.EncodeToString(pubDer), nil
}

// --- trial bookkeeping ---

type trialRecord struct {
	FirstRun int64 `json:"firstRun"` // unix millis
	LastSeen int64 `json:"lastSeen"` // unix millis, guards clock rollback
}

// trialDaysLeft creates the trial record on first run and returns
// whole days remaining. Rolling the clock back does not extend the
// trial: elapsed time is measured against the latest time ever seen.
func trialDaysLeft(dataDir string, now time.Time) int {
	path := filepath.Join(dataDir, "trial.json")
	var rec trialRecord
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &rec)
	}
	nowMs := now.UnixMilli()
	if rec.FirstRun <= 0 {
		rec.FirstRun = nowMs
	}
	if nowMs > rec.LastSeen {
		rec.LastSeen = nowMs
	}
	if b, err := json.Marshal(rec); err == nil {
		_ = os.MkdirAll(dataDir, 0700)
		tmp := path + ".tmp"
		if os.WriteFile(tmp, b, 0600) == nil {
			_ = os.Rename(tmp, path)
		}
	}
	elapsed := time.Duration(rec.LastSeen-rec.FirstRun) * time.Millisecond
	left := TrialDays - int(elapsed/(24*time.Hour))
	if left < 0 {
		left = 0
	}
	return left
}

// --- status / activation ---

func licenseFilePath(dataDir string) string {
	return filepath.Join(dataDir, "license.dat")
}

type licenseEnv struct {
	dataDir   string
	macs      []string
	publicKey string
	now       time.Time
}

func (e licenseEnv) status() LicenseStatus {
	code, primaryMac := machineIdentity(e.dataDir, e.macs)
	st := LicenseStatus{
		MachineCode:   code,
		MacAddress:    primaryMac,
		Version:       AppVersion,
		DaysLeft:      -1,
		TrialDaysLeft: trialDaysLeft(e.dataDir, e.now),
		Features:      AllFeatures,
	}
	if e.publicKey == "" {
		st.State = "no-key"
		st.Message = "此构建未配置正式授权公钥（占位），全部功能可用；正式发布前需替换公钥，见发布文档。"
		return st
	}
	stored, _ := os.ReadFile(licenseFilePath(e.dataDir))
	storedCode := strings.Join(strings.Fields(string(stored)), "")
	if storedCode != "" {
		info, err := verifyLicenseCode(storedCode, e.publicKey)
		switch {
		case err != nil:
			st.State = "invalid"
			st.Message = "已保存的授权码校验失败：" + err.Error() + "。请重新激活；已有数据不受影响。"
		case !machineMatches(info.MacAddress, e.dataDir, e.macs):
			st.State = "invalid"
			st.Message = "授权码与当前设备不匹配（换机或换网卡后需换码）。已有数据不受影响。"
		case info.ExpireDate > 0 && e.now.UnixMilli() > info.ExpireDate:
			st.State = "expired"
			st.ExpiresAt = time.UnixMilli(info.ExpireDate).Format("2006-01-02")
			st.DaysLeft = 0
			st.Message = "授权已于 " + st.ExpiresAt + " 到期，请续期。已有数据、著录与检索仍可使用。"
		default:
			st.State = "licensed"
			if len(info.Features) > 0 {
				st.Features = info.Features
			}
			if info.ExpireDate > 0 {
				st.ExpiresAt = time.UnixMilli(info.ExpireDate).Format("2006-01-02")
				st.DaysLeft = int(time.Duration(info.ExpireDate-e.now.UnixMilli()) * time.Millisecond / (24 * time.Hour))
				if st.DaysLeft < 0 {
					st.DaysLeft = 0
				}
				st.Message = fmt.Sprintf("已授权，到期 %s（剩 %d 天）。", st.ExpiresAt, st.DaysLeft)
			} else {
				st.Message = "已授权（永久）。"
			}
			return st
		}
		// Invalid/expired license: fall through to trial if any left.
		if st.TrialDaysLeft > 0 {
			st.Features = AllFeatures
			st.Message += fmt.Sprintf("试用期还剩 %d 天，期间功能不受限。", st.TrialDaysLeft)
			return st
		}
		st.Restricted = true
		st.Features = nil
		return st
	}
	if st.TrialDaysLeft > 0 {
		st.State = "trial"
		st.Message = fmt.Sprintf("试用期还剩 %d 天，功能不受限。把机器码发给管理员获取授权码后在此激活。", st.TrialDaysLeft)
		return st
	}
	st.State = "unlicensed"
	st.Restricted = true
	st.Features = nil
	st.Message = "试用期已结束，新的批量转换需要授权；已有数据、著录与检索仍可使用。把机器码发给管理员获取授权码。"
	return st
}

func defaultLicenseEnv(dataDir string) licenseEnv {
	return licenseEnv{
		dataDir:   dataDir,
		macs:      systemMacs(),
		publicKey: configuredPublicKey(),
		now:       time.Now(),
	}
}

// CurrentLicenseStatus reports activation/trial state for the UI.
func CurrentLicenseStatus(dataDir string) LicenseStatus {
	return defaultLicenseEnv(dataDir).status()
}

// HasFeature reports whether a feature may run under this status.
func (s LicenseStatus) HasFeature(feature string) bool {
	if s.Restricted {
		return false
	}
	for _, f := range s.Features {
		if f == feature {
			return true
		}
	}
	return false
}

// RequireFeature is the restriction gate for conversion entry
// points. It never blocks access to existing data.
func RequireFeature(dataDir, feature string) error {
	st := CurrentLicenseStatus(dataDir)
	if st.HasFeature(feature) {
		return nil
	}
	if st.Restricted {
		return errors.New(st.Message)
	}
	return fmt.Errorf("当前授权不包含「%s」功能，请联系管理员升级授权。已有数据不受影响。", feature)
}

func (e licenseEnv) activate(code string) (LicenseStatus, error) {
	code = strings.Join(strings.Fields(code), "")
	if code == "" {
		return e.status(), errors.New("授权码不能为空")
	}
	if e.publicKey == "" {
		return e.status(), errors.New("此构建未配置正式授权公钥，无法激活；全部功能已可用。正式发布前需替换公钥。")
	}
	info, err := verifyLicenseCode(code, e.publicKey)
	if err != nil {
		return e.status(), err
	}
	if !machineMatches(info.MacAddress, e.dataDir, e.macs) {
		return e.status(), errors.New("授权码与当前设备不匹配，请核对机器码后重新发码")
	}
	if info.ExpireDate > 0 && e.now.UnixMilli() > info.ExpireDate {
		return e.status(), errors.New("授权码已过期")
	}
	if err := os.MkdirAll(e.dataDir, 0700); err != nil {
		return e.status(), err
	}
	tmp := licenseFilePath(e.dataDir) + ".tmp"
	if err := os.WriteFile(tmp, []byte(code+"\n"), 0600); err != nil {
		return e.status(), err
	}
	if err := os.Rename(tmp, licenseFilePath(e.dataDir)); err != nil {
		return e.status(), err
	}
	return e.status(), nil
}

// ActivateLicense validates and stores a pasted license code.
func ActivateLicense(dataDir, code string) (LicenseStatus, error) {
	return defaultLicenseEnv(dataDir).activate(code)
}

// ImportLicenseFile activates from a file containing the code text
// (e.g. a legacy license.dat or a .txt sent by the issuer).
func ImportLicenseFile(dataDir, path string) (LicenseStatus, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return CurrentLicenseStatus(dataDir), err
	}
	if len(b) > 64*1024 {
		return CurrentLicenseStatus(dataDir), errors.New("授权文件过大，不是有效的授权码文件")
	}
	return ActivateLicense(dataDir, string(b))
}

// DeactivateLicense removes the stored code (unbind). Data is kept.
func DeactivateLicense(dataDir string) (LicenseStatus, error) {
	err := os.Remove(licenseFilePath(dataDir))
	if err != nil && !os.IsNotExist(err) {
		return CurrentLicenseStatus(dataDir), err
	}
	return CurrentLicenseStatus(dataDir), nil
}

// asn1 helpers kept for issuer compatibility checks in tests.
type ecdsaSignature struct{ R, S *big.Int }

func derSignatureValid(sig []byte) bool {
	var parsed ecdsaSignature
	rest, err := asn1.Unmarshal(sig, &parsed)
	return err == nil && len(rest) == 0 && parsed.R != nil && parsed.S != nil
}

// featureForOp maps a batch operation to its license feature.
func featureForOp(op string) string {
	switch op {
	case "ocr", "table":
		return "ocr"
	case "ofd":
		return "ofd"
	case "office":
		return "office"
	default: // convert, process, unknown
		return "convert"
	}
}
