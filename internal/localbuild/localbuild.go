// Package localbuild 是 execution-service exporter/buildsvc 的本地移植：
// Godot 无头多目标导出（web/android/arcade 及本机试玩目标 windows/macos/linux）、
// Android keystore 环境变量注入（占位替换→导出→还原，与云端同款流程）、
// APK 签名指纹校验，超时口径 10 分钟。
package localbuild

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/gamearena/arena-toolkit/internal/apierr"
	"github.com/gamearena/arena-toolkit/internal/godotenv"
)

// Presets 目标到导出预设名的映射，与 export_presets.cfg 模板一致。
// windows/macos/linux 为本机试玩目标（当前宿主系统可直接运行版本，无需 Godot 编辑器）。
var Presets = map[string]string{
	"web":     "Web",
	"android": "Android",
	"arcade":  "Linux/X11",
	"windows": "Windows Desktop",
	"macos":   "macOS",
	"linux":   "Linux/X11",
}

// HostTarget 返回当前宿主系统对应的本机试玩构建目标（windows/macos/linux）。
func HostTarget() string {
	switch runtime.GOOS {
	case "windows":
		return "windows"
	case "darwin":
		return "macos"
	default:
		return "linux"
	}
}

// Result 单目标构建结果。
type Result struct {
	Target     string `json:"target"`
	Preset     string `json:"preset"`
	OutputPath string `json:"path"`
	SHA256     string `json:"sha256"`
	Size       int64  `json:"size"`
	// CertSHA256 仅 Android：apksigner 打印的签名证书 SHA-256 指纹（冒号分隔原文）。
	CertSHA256 string `json:"cert_sha256,omitempty"`
}

// Exporter 本地导出执行器。
type Exporter struct {
	GodotBin string
	Timeout  time.Duration
	// RunExport 可注入以便测试；为 nil 时走真实 Godot 子进程。
	RunExport func(ctx context.Context, bin, projectDir, preset, outFile string) error
	// VerifyAPK 可注入以便测试；为 nil 时查找 apksigner 并执行。
	VerifyAPK func(ctx context.Context, apkPath string) (string, error)
	// EnsureTemplate 可注入以便测试；为 nil 时走 godotenv 的真实模板安装。
	EnsureTemplate func(projectDir, version string) error
}

func (e *Exporter) timeout() time.Duration {
	if e.Timeout <= 0 {
		return 10 * time.Minute
	}
	return e.Timeout
}

// Export 执行单目标导出并返回产物信息。
func (e *Exporter) Export(ctx context.Context, projectDir, target, outDir string) (Result, error) {
	preset, ok := Presets[target]
	if !ok {
		return Result{}, apierr.Invalid(fmt.Sprintf("unsupported build target %q (web|android|arcade|windows|macos|linux)", target)).
			WithDetails(map[string]any{"targets": []string{"web", "android", "arcade", "windows", "macos", "linux"}})
	}
	if e.GodotBin == "" {
		return Result{}, apierr.Unavailable("未找到 Godot 可执行文件").
			WithDetails(map[string]any{"hint": godotenv.InstallHintGodot()})
	}
	presetBytes, err := os.ReadFile(filepath.Join(projectDir, "export_presets.cfg"))
	if err != nil {
		return Result{}, apierr.Invalid("缺少 export_presets.cfg，无法导出")
	}
	if !strings.Contains(string(presetBytes), `name="`+preset+`"`) {
		return Result{}, apierr.Invalid("导出预设缺少 " + preset + " 预设")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return Result{}, apierr.Wrap(err, apierr.CodeUnavailable, "create output dir failed")
	}
	outFile := filepath.Join(outDir, OutputName(target))

	exportCtx, cancel := context.WithTimeout(ctx, e.timeout())
	defer cancel()

	if target == "android" {
		// Gradle 构建额外要求项目模板已安装且 ETC2/ASTC 导入开启：模板缺失时
		// Godot 以“模板未安装”阻断，ETC2 缺失时校验静默失败（空错误列表），后者
		// 必须在本地提前拦截并给出可操作提示。
		if strings.Contains(string(presetBytes), "gradle_build/use_gradle_build=true") {
			if err := checkEtc2Import(projectDir); err != nil {
				return Result{}, err
			}
			if err := e.ensureAndroidTemplate(projectDir); err != nil {
				return Result{}, err
			}
		}
		restore, err := applyKeystore(projectDir, presetBytes)
		if err != nil {
			return Result{}, err
		}
		defer restore()
	}

	run := e.RunExport
	if run == nil {
		run = func(ctx context.Context, bin, dir, presetName, out string) error {
			// 输出写文件而非管道：Godot 拉起的 Gradle daemon 会继承并长期持有
			// stdout 管道，管道读取等不到 EOF 会挂死到超时（与服务端原版一致，
			// 用日志文件承接输出）。失败时从文件尾部取错误上下文。
			logFile, err := os.CreateTemp("", "arena-godot-export-*.log")
			if err != nil {
				return apierr.Wrap(err, apierr.CodeUnavailable, "create export log failed")
			}
			defer os.Remove(logFile.Name())
			cmd := exec.CommandContext(ctx, bin, "--headless", "--path", dir, "--export-release", presetName, out)
			cmd.Stdout = logFile
			cmd.Stderr = logFile
			runErr := cmd.Run()
			_ = logFile.Close()
			if runErr != nil {
				data, _ := os.ReadFile(logFile.Name())
				return fmt.Errorf("godot export failed: %w: %s", runErr, tailLines(string(data), 8))
			}
			return nil
		}
	}
	if err := run(exportCtx, e.GodotBin, projectDir, preset, outFile); err != nil {
		if ctx.Err() != nil || exportCtx.Err() != nil {
			return Result{}, apierr.Timeout("godot export timed out: " + err.Error())
		}
		return Result{}, err
	}

	info, err := os.Stat(outFile)
	if err != nil {
		return Result{}, apierr.Wrap(err, apierr.CodeUpstreamFailure, "export produced no output file")
	}
	hash, err := hashFile(outFile)
	if err != nil {
		return Result{}, apierr.Wrap(err, apierr.CodeUpstreamFailure, "hash build output failed")
	}
	result := Result{Target: target, Preset: preset, OutputPath: outFile, SHA256: hash, Size: info.Size()}

	if target == "android" {
		verify := e.VerifyAPK
		if verify == nil {
			verify = verifyAPKSigner
		}
		cert, err := verify(exportCtx, outFile)
		if err != nil {
			return Result{}, err
		}
		result.CertSHA256 = cert
	}
	return result, nil
}

// applyKeystore 把环境变量中的签名材料替换进预设占位符，返回还原函数。
// 未配置直接失败：宁可构建失败，不产出未签名 APK。口令仅在导出期间以 0600 临时写入预设文件，
// 导出结束由调用方 defer 还原占位符；还原失败记到 stderr（口令可能残留，需人工处理）。
func applyKeystore(projectDir string, original []byte) (func(), error) {
	path := strings.TrimSpace(os.Getenv("ARENA_KEYSTORE_PATH"))
	alias := strings.TrimSpace(os.Getenv("ARENA_KEYSTORE_ALIAS"))
	password := os.Getenv("ARENA_KEYSTORE_PASSWORD")
	if path == "" {
		return nil, apierr.Unavailable("Android keystore 未配置（ARENA_KEYSTORE_PATH）").WithDetails(map[string]any{
			"hint": "在环境变量中设置 ARENA_KEYSTORE_PATH / ARENA_KEYSTORE_ALIAS / ARENA_KEYSTORE_PASSWORD；keystore 请备份到密码管理器，丢失将无法覆盖升级同一 APK",
		})
	}
	if _, err := os.Stat(path); err != nil {
		return nil, apierr.Unavailable("Android keystore 文件不存在: " + path)
	}
	content := string(original)
	escape := func(s string) string {
		s = strings.ReplaceAll(s, "\\", "\\\\")
		s = strings.ReplaceAll(s, "\"", "\\\"")
		return s
	}
	// 长占位符必须先替换：__KEYSTORE_RELEASE__ 是另外两个占位符的前缀，
	// 先替换短的会把后两者写成 "<路径>_USER__" 之类的残缺值。
	// 值按 Godot 字符串字面量转义（路径反斜杠、引号）。
	content = strings.ReplaceAll(content, "__KEYSTORE_RELEASE_PASSWORD__", escape(password))
	content = strings.ReplaceAll(content, "__KEYSTORE_RELEASE_USER__", escape(alias))
	content = strings.ReplaceAll(content, "__KEYSTORE_RELEASE__", escape(path))
	presetPath := filepath.Join(projectDir, "export_presets.cfg")
	if err := os.WriteFile(presetPath, []byte(content), 0o600); err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUnavailable, "write export presets failed")
	}
	return func() {
		if err := os.WriteFile(presetPath, original, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "arena-toolkit: restore export presets failed (keystore password may remain in %s): %v\n", presetPath, err)
		}
	}, nil
}

// verifyAPKSigner 调用 apksigner verify --print-certs 并提取证书 SHA-256 指纹。
func verifyAPKSigner(ctx context.Context, apkPath string) (string, error) {
	bin := strings.TrimSpace(os.Getenv("ARENA_APKSIGNER_BIN"))
	if bin == "" {
		if found, err := exec.LookPath("apksigner"); err == nil {
			bin = found
		} else if sdk := os.Getenv("ANDROID_HOME"); sdk != "" {
			bin = findApksignerInSDK(sdk)
		}
	}
	if bin == "" {
		return "", apierr.Unavailable("未找到 apksigner，无法校验 APK 签名").WithDetails(map[string]any{
			"hint": "安装 Android SDK build-tools 并把 apksigner 加入 PATH，或设置 ARENA_APKSIGNER_BIN",
		})
	}
	args := []string{"verify", "--print-certs", apkPath}
	cmd := exec.CommandContext(ctx, bin, args...)
	if strings.HasSuffix(strings.ToLower(bin), ".bat") {
		cmd = exec.CommandContext(ctx, "cmd", append([]string{"/c", bin}, args...)...)
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", apierr.Wrap(err, apierr.CodeUpstreamFailure, "apksigner verify failed: "+tailLines(string(output), 4))
	}
	for _, line := range strings.Split(string(output), "\n") {
		if strings.Contains(line, "SHA-256") {
			if idx := strings.Index(line, ":"); idx >= 0 {
				return strings.TrimSpace(line[idx+1:]), nil
			}
		}
	}
	return "", apierr.New(apierr.CodeUpstreamFailure, "apksigner output has no SHA-256 fingerprint")
}

func findApksignerInSDK(sdk string) string {
	entries, err := os.ReadDir(filepath.Join(sdk, "build-tools"))
	if err != nil {
		return ""
	}
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for _, name := range names {
		for _, binName := range []string{"apksigner", "apksigner.bat"} {
			candidate := filepath.Join(sdk, "build-tools", name, binName)
			if _, err := os.Stat(candidate); err == nil {
				return candidate
			}
		}
	}
	return ""
}

// OutputName 返回目标的导出产物文件名（相对其目标输出目录）。
// macos 产物为 zip（内含 .app），保持单文件以便哈希与登记；windows 为可执行文件，
// linux/arcade 为 ELF 二进制（同目录另有 .pck 数据文件）。
func OutputName(target string) string {
	switch target {
	case "web":
		return "index.html"
	case "android":
		return "game.apk"
	case "windows":
		return "game.exe"
	case "macos":
		return "game.zip"
	default:
		return "game.x86_64"
	}
}

func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func tailLines(text string, n int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

// HashProjectTree 计算工程树哈希（相对路径+内容哈希的规范拼接），
// 排除 .git/.godot/.game-arena 与默认构建输出，存在性集合变化即哈希变化。
func HashProjectTree(root string) (string, error) {
	excluded := map[string]bool{".git": true, ".godot": true, ".game-arena": true}
	var lines []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		parts := strings.Split(rel, string(filepath.Separator))
		if excluded[parts[0]] {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		hash, err := hashFile(path)
		if err != nil {
			return err
		}
		lines = append(lines, filepath.ToSlash(rel)+"="+hash)
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:]), nil
}
