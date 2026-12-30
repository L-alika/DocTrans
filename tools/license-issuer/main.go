// Command license-issuer is the offline ECDSA license issuer for
// DocTrans (Go edition). It produces codes in the exact legacy V2
// format, so codes issued here also verify in the Java/Electron
// edition (when bound to a MAC) and vice versa.
//
// Usage:
//
//	go run . keygen                       # first time: create key pair
//	go run . DT-XXXX-XXXX-XXXX-XXXX 365   # issue, bound to machine code
//	go run . AA-BB-CC-DD-EE-FF 0          # issue, bound to MAC (legacy)
//	go run . AA-BB-CC-DD-EE-FF 365 -features convert,ocr
//
// The private key (license-private.txt in the working directory) is
// the whole security of the licensing scheme: keep it offline,
// backed up, never commit it, never ship it, never paste it into
// chat or issues. See README.md in this directory and
// docs/license-guide.md.
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	privateFile = "license-private.txt"
	publicFile  = "license-public.txt"
)

var (
	macPattern         = regexp.MustCompile(`^([0-9A-Fa-f]{2}[:-]){5}([0-9A-Fa-f]{2})$`)
	machineCodePattern = regexp.MustCompile(`^DT(-[0-9A-Fa-f]{4}){4}$`)
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "keygen" {
		if err := keygen(); err != nil {
			fatal(err)
		}
		return
	}
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "用法:")
		fmt.Fprintln(os.Stderr, "  license-issuer keygen                      # 首次生成密钥对")
		fmt.Fprintln(os.Stderr, "  license-issuer <机器码或MAC> <天数> [-features convert,ocr,ofd,office,archive,tasks]")
		fmt.Fprintln(os.Stderr, "天数 0 = 永久；不写 -features = 全部功能（与旧版码一致）")
		os.Exit(2)
	}
	binding := strings.TrimSpace(os.Args[1])
	switch {
	case macPattern.MatchString(binding):
		binding = strings.ToUpper(strings.ReplaceAll(binding, ":", "-"))
	case machineCodePattern.MatchString(binding):
		binding = strings.ToUpper(binding)
	default:
		fatal(fmt.Errorf("机器码或 MAC 地址格式不正确：%s", binding))
	}
	days, err := strconv.Atoi(os.Args[2])
	if err != nil || days < 0 {
		fatal(fmt.Errorf("天数必须是非负整数（0表示永久）"))
	}
	var features []string
	for i := 3; i < len(os.Args); i++ {
		if os.Args[i] == "-features" && i+1 < len(os.Args) {
			for _, f := range strings.Split(os.Args[i+1], ",") {
				if f = strings.TrimSpace(f); f != "" {
					features = append(features, f)
				}
			}
			i++
		} else {
			fatal(fmt.Errorf("未知参数：%s", os.Args[i]))
		}
	}
	code, err := issue(binding, days, features)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("绑定: %s\n", binding)
	if days > 0 {
		fmt.Printf("期限: %d 天（至 %s）\n", days,
			time.Now().Add(time.Duration(days)*24*time.Hour).Format("2006-01-02"))
	} else {
		fmt.Println("期限: 永久")
	}
	if len(features) > 0 {
		fmt.Printf("功能: %s\n", strings.Join(features, ","))
	}
	fmt.Println("========== 授权码 (请完整复制) ==========")
	fmt.Println(code)
	fmt.Printf("长度: %d 字符\n", len(code))
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "错误:", err)
	os.Exit(1)
}

func keygen() error {
	for _, name := range []string{privateFile, publicFile} {
		if _, err := os.Stat(name); err == nil {
			abs, _ := filepath.Abs(name)
			return fmt.Errorf("密钥文件已存在，拒绝覆盖：%s。确需轮换请先备份并移走旧文件，且已发出的授权码将随公钥更换失效", abs)
		}
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	privDer, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return err
	}
	pubDer, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		return err
	}
	if err := os.WriteFile(privateFile,
		[]byte(base64.StdEncoding.EncodeToString(privDer)+"\n"), 0600); err != nil {
		return err
	}
	pub := base64.StdEncoding.EncodeToString(pubDer)
	if err := os.WriteFile(publicFile, []byte(pub+"\n"), 0644); err != nil {
		return err
	}
	absPriv, _ := filepath.Abs(privateFile)
	absPub, _ := filepath.Abs(publicFile)
	fmt.Println("密钥对已生成:")
	fmt.Printf("  私钥: %s（离线保管，绝不入库/外发/随包分发）\n", absPriv)
	fmt.Printf("  公钥: %s\n", absPub)
	fmt.Println("把公钥填入 desktop/internal/core/license.go 的 LicensePublicKeyB64，")
	fmt.Println("或构建时用 -ldflags \"-X doctrans/desktop/internal/core.LicensePublicKeyB64=<公钥>\" 注入。")
	fmt.Println(pub)
	return nil
}

// payload field order/names match the legacy Java payload exactly.
type payload struct {
	MacAddress string   `json:"macAddress"`
	BindDate   int64    `json:"bindDate"`
	ExpireDate int64    `json:"expireDate"`
	Version    int      `json:"version"`
	Features   []string `json:"features,omitempty"`
}

func issue(binding string, days int, features []string) (string, error) {
	raw, err := os.ReadFile(privateFile)
	if err != nil {
		return "", fmt.Errorf("未找到私钥 %s，请先运行 keygen（并确认在发码目录运行）", privateFile)
	}
	der, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(raw)), ""))
	if err != nil {
		return "", fmt.Errorf("私钥文件损坏（应为 PKCS8 Base64 一行）")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return "", fmt.Errorf("私钥文件损坏（应为 PKCS8 Base64 一行）")
	}
	priv, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return "", fmt.Errorf("私钥不是 ECDSA 密钥")
	}
	now := time.Now()
	p := payload{MacAddress: binding, BindDate: now.UnixMilli(), Version: 2, Features: features}
	if days > 0 {
		p.ExpireDate = now.Add(time.Duration(days) * 24 * time.Hour).UnixMilli()
	}
	payloadBytes, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(payloadBytes)
	signature, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	return "V2." + enc.EncodeToString(payloadBytes) + "." + enc.EncodeToString(signature), nil
}
