package fixedwebview

import (
	"errors"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// WebView2 can replace the supplied private folder and profile via policy.
// Read only relevant application and wildcard values. Never edit policy.
func checkPlatform(exe string) error {
	if strings.HasPrefix(exe, `\\`) {
		return errors.New("固定版组件需要本机磁盘路径")
	}
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		for _, setting := range []string{"BrowserExecutableFolder", "UserDataFolder", "AdditionalBrowserArguments"} {
			k, err := registry.OpenKey(root, `Software\Policies\Microsoft\Edge\WebView2\`+setting, registry.QUERY_VALUE)
			if errors.Is(err, registry.ErrNotExist) {
				continue
			}
			if err != nil {
				return errors.New("无法核对 WebView2 策略，请联系管理员")
			}
			for _, id := range []string{filepath.Base(exe), "*"} {
				value, _, err := k.GetStringValue(id)
				if value != "" || (err != nil && !errors.Is(err, registry.ErrNotExist)) {
					k.Close()
					return errors.New("检测到外部 WebView2 策略 " + setting + "，请联系管理员")
				}
			}
			k.Close()
		}
	}
	return nil
}
