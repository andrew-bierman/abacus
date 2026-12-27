package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

const (
	updateHintEvery   = 24 * time.Hour
	updateHintTimeout = 3 * time.Second
)

type updateHintCache struct {
	CheckedAt time.Time `json:"checked_at"`
	Tag       string    `json:"tag"`
}

// UpdateHint is the one line the terminal cockpit shows when a newer release exists, or "" (nothing to say, or not
// allowed to look). It never runs in CI (CI is set), without a terminal, on a development build, with
// ABACUS_UPDATE_CHECK=0 (or off), or with `update_check` set to off. It reads only the latest release's number from
// github.com (no API quota, nothing sent about the machine), at most once a day: the answer is kept in the state
// folder. A failure says nothing. The caller skips demo mode. `abacus update --check` stays the explicit command.
func UpdateHint(ctx context.Context, d Deps) string {
	if v := strings.ToLower(d.getenv("ABACUS_UPDATE_CHECK")); v == "0" || v == "off" || d.getenv("CI") != "" {
		return ""
	}
	if !versionRE.MatchString(d.Version) || !interactive(d.Out) {
		return ""
	}
	if c, err := d.configStoreOrDefault().Load(); err != nil || c.UpdateCheck == "off" {
		return ""
	}
	tag := d.latestForHint(ctx)
	if !versionRE.MatchString(tag) || !versionNewer(tag, d.Version) {
		return ""
	}
	exe := ""
	if d.Exe != nil {
		exe, _ = d.Exe()
	} else {
		exe, _ = os.Executable()
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	switch installKind(exe) {
	case installBrew:
		return fmt.Sprintf("Update available: %s. Update with: brew upgrade abacus", tag)
	case installApp:
		return fmt.Sprintf("Update available: %s. The Abacus app updates itself (Abacus > Check for Updates)", tag)
	}
	return fmt.Sprintf("Update available: %s. Run: abacus update", tag)
}

// latestForHint is the latest release tag, from the once-a-day cache or github.com.
func (d Deps) latestForHint(ctx context.Context) string {
	path, perr := core.DefaultUpdateCheckPath()
	now := d.now()
	if perr == nil {
		var c updateHintCache
		if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &c) == nil && now.Sub(c.CheckedAt) >= 0 && now.Sub(c.CheckedAt) < updateHintEvery {
			return c.Tag
		}
	}
	src := d.Update
	if src.DownloadURL == "" {
		src.DownloadURL = "https://github.com"
	}
	if src.Client == nil {
		src.Client = &http.Client{Timeout: updateHintTimeout}
	}
	ctx, cancel := context.WithTimeout(ctx, updateHintTimeout)
	defer cancel()
	tag, err := src.releaseTag(ctx, "")
	if err != nil {
		return ""
	}
	if perr == nil && versionRE.MatchString(tag) {
		if b, err := json.Marshal(updateHintCache{CheckedAt: now, Tag: tag}); err == nil {
			_ = os.MkdirAll(filepath.Dir(path), 0o700)
			_ = writeAtomicMode(path, b, 0o600) // not in place: another abacus reading it must never see it half written
		}
	}
	return tag
}
