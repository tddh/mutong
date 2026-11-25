package inspection

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setTestPluginDir(t *testing.T, dir string) {
	t.Helper()
	old := pluginDir
	pluginDir = dir
	t.Cleanup(func() { pluginDir = old })
}

func writePluginFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

const okPluginScript = "#!/bin/sh\nprintf '{\"findings\":[{\"resource\":\"r1\",\"namespace\":\"ns\",\"severity\":\"warning\",\"message\":\"m\"}]}'\n"

func TestCheckCommandWhitelistedPlugin(t *testing.T) {
	dir := t.TempDir()
	setTestPluginDir(t, dir)
	writePluginFile(t, filepath.Join(dir, "ok.sh"), okPluginScript, 0o755)

	rule := Rule{Name: "ok", Check: CheckConfig{Type: "command", Command: "ok.sh"}}
	findings, err := checkCommand(rule, nil)
	if err != nil {
		t.Fatalf("whitelisted plugin must run: %v", err)
	}
	if len(findings) != 1 || findings[0].Resource != "r1" {
		t.Fatalf("unexpected findings: %+v", findings)
	}
}

func TestResolvePluginRejectsOutsideDir(t *testing.T) {
	dir := t.TempDir()
	setTestPluginDir(t, dir)
	outside := filepath.Join(t.TempDir(), "outside.sh")
	writePluginFile(t, outside, okPluginScript, 0o755)

	if _, _, err := resolvePlugin(outside); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("absolute path outside dir must be rejected, got %v", err)
	}
}

func TestResolvePluginRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	setTestPluginDir(t, dir)
	evilName := "evil-" + filepath.Base(dir) + ".sh"
	writePluginFile(t, filepath.Join(filepath.Dir(dir), evilName), okPluginScript, 0o755)

	if _, _, err := resolvePlugin("../" + evilName); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("path traversal must be rejected, got %v", err)
	}
}

func TestResolvePluginRejectsSymlinkEscape(t *testing.T) {
	dir := t.TempDir()
	setTestPluginDir(t, dir)
	outside := filepath.Join(t.TempDir(), "target.sh")
	writePluginFile(t, outside, okPluginScript, 0o755)
	if err := os.Symlink(outside, filepath.Join(dir, "link.sh")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	if _, _, err := resolvePlugin("link.sh"); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("symlink escaping dir must be rejected, got %v", err)
	}
}

func TestResolvePluginRejectsNonExecutable(t *testing.T) {
	dir := t.TempDir()
	setTestPluginDir(t, dir)
	writePluginFile(t, filepath.Join(dir, "data.txt"), okPluginScript, 0o644)

	if _, _, err := resolvePlugin("data.txt"); err == nil || !strings.Contains(err.Error(), "not an executable") {
		t.Fatalf("non-executable file must be rejected, got %v", err)
	}
}

func TestResolvePluginMissingDirFailsClosed(t *testing.T) {
	setTestPluginDir(t, filepath.Join(t.TempDir(), "does-not-exist"))

	if _, _, err := resolvePlugin("ok.sh"); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("missing plugin dir must fail closed, got %v", err)
	}
}

func TestResolvePluginEmptyCommand(t *testing.T) {
	setTestPluginDir(t, t.TempDir())
	if _, _, err := resolvePlugin("   "); err == nil {
		t.Fatal("empty command must be rejected")
	}
}

func TestCheckCommandNoShellInterpretation(t *testing.T) {
	dir := t.TempDir()
	setTestPluginDir(t, dir)
	writePluginFile(t, filepath.Join(dir, "ok.sh"), okPluginScript, 0o755)
	marker := filepath.Join(t.TempDir(), "pwned")

	// 分号拼接不会被解释为第二条命令：整个 "ok.sh;" 被视为插件名，找不到即失败。
	rule := Rule{Name: "inject", Check: CheckConfig{Type: "command", Command: "ok.sh; touch " + marker}}
	if _, err := checkCommand(rule, nil); err == nil {
		t.Fatal("shell metacharacters must not be interpreted")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("injected command executed, marker exists: %v", err)
	}

	// 命令替换作为字面参数传递，不执行。
	rule = Rule{Name: "subst", Check: CheckConfig{Type: "command", Command: "ok.sh $(touch " + marker + ")"}}
	findings, err := checkCommand(rule, nil)
	if err != nil {
		t.Fatalf("literal args must not break plugin: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("unexpected findings: %+v", findings)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("command substitution executed, marker exists: %v", err)
	}
}
