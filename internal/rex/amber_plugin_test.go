package rex

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The Amber-installable plugin lives in rex/lua/abacus (Amber loads rex/lua when it exists, and the
// module name defaults to the repository name). Its Lua tests stub Rex and run headless; a real Rex is
// checked by hand with `rex config check`. The Lua run skips when no Lua 5.1-compatible interpreter is
// on PATH (CI installs luajit).
func TestAmberPluginLayout(t *testing.T) {
	if _, err := os.Stat("../../rex/lua/abacus/init.lua"); err != nil {
		t.Fatalf("Amber needs rex/lua/abacus/init.lua: %v", err)
	}
	b, _ := os.ReadFile("../../rex/lua/abacus/init.lua")
	src := string(b)
	for _, bad := range []string{"os.execute", "io.popen", "io.open", "os.remove", "os.rename", "close_window", "close_layer", "set_window_label", "set_block_label", "rex.bind", "rex.set(", "block.call", "debug.getinfo"} {
		if strings.Contains(src, bad) {
			t.Errorf("the plugin must not use %s", bad)
		}
	}
	doc, _ := os.ReadFile("../../docs/rex.md")
	for _, want := range []string{`"andrew-bierman/abacus"`, "amber install andrew-bierman/abacus", "abacus_ready", "abacus_status"} {
		if !strings.Contains(string(doc), want) {
			t.Errorf("docs/rex.md must show %s", want)
		}
	}
}

func TestAmberPluginLuaTests(t *testing.T) {
	interp := ""
	for _, name := range []string{"luajit", "lua5.1", "lua51"} {
		if p, err := exec.LookPath(name); err == nil {
			interp = p
			break
		}
	}
	if interp == "" {
		t.Skip("no luajit or lua5.1 on PATH")
	}
	cmd := exec.Command(interp, "rex/test/abacus_test.lua")
	cmd.Dir = "../.."
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("lua tests failed: %v\n%s", err, out)
	}
}
