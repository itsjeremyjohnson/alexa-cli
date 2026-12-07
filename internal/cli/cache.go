package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/itsjeremyjohnson/alexa-cli/internal/alexa"
)

// cacheTTL is how long a cached list serves name resolution.
const cacheTTL = 10 * time.Minute

// cacheVersion changes when the file layout changes; a file with another
// version is ignored.
const cacheVersion = 1

// cacheFileData is the cache file. It holds only the parsed lists: names,
// ids, serials and group members. No cookie and no raw response goes in.
type cacheFileData struct {
	Version  int            `json:"version"`
	Snapshot alexa.Snapshot `json:"snapshot"`
}

// fileCache is an alexa.Cache in one 0600 JSON file.
type fileCache struct{ path string }

func (c fileCache) Load() alexa.Snapshot {
	b, err := os.ReadFile(c.path)
	if err != nil {
		return alexa.Snapshot{}
	}
	var d cacheFileData
	if json.Unmarshal(b, &d) != nil || d.Version != cacheVersion {
		return alexa.Snapshot{}
	}
	return d.Snapshot
}

// Save writes the snapshot. A failure only costs a later fetch, so it is
// not reported.
func (c fileCache) Save(s alexa.Snapshot) {
	b, err := json.Marshal(cacheFileData{Version: cacheVersion, Snapshot: s})
	if err != nil {
		return
	}
	writePrivateFile(c.path, b)
}

// cacheDir is $XDG_CACHE_HOME/alexa-cli, else ~/.cache/alexa-cli, or "".
func cacheDir(getenv func(string) string) string {
	if d := getenv("XDG_CACHE_HOME"); d != "" {
		return filepath.Join(d, "alexa-cli")
	}
	if h := getenv("HOME"); h != "" {
		return filepath.Join(h, ".cache", "alexa-cli")
	}
	return ""
}

// cachePath is the cache file for one cookie file, domain and base URL:
// <domain>-<first 12 hex digits of sha256(cookie path, domain, base URL)>.
// It is "" when the cache is off (ALEXA_CACHE=off), there is no cache
// directory, or no cookie file is in use: --cookie values alone name no
// account to key on.
func cachePath(getenv func(string) string, s settings, baseURL string) string {
	if strings.EqualFold(strings.TrimSpace(getenv("ALEXA_CACHE")), "off") || s.cookiesPath == "" {
		return ""
	}
	dir := cacheDir(getenv)
	if dir == "" {
		return ""
	}
	abs, err := filepath.Abs(s.cookiesPath)
	if err != nil {
		abs = s.cookiesPath
	}
	sum := sha256.Sum256([]byte(abs + "\x00" + s.domain + "\x00" + baseURL))
	return filepath.Join(dir, s.domain+"-"+hex.EncodeToString(sum[:])[:12]+".json")
}

// cacheAge renders how old cached lists are, as " [cached 3m]", or "" for
// lists fetched in this run.
func cacheAge(h *alexa.Home) string {
	if h == nil || h.CachedAt.IsZero() {
		return ""
	}
	d := now().Sub(h.CachedAt)
	if d < time.Minute {
		return fmt.Sprintf(" [cached %ds]", int(d.Seconds()))
	}
	return fmt.Sprintf(" [cached %dm]", int(d.Minutes()))
}

func runCacheClear(a *app, _ []string) (*result, error) {
	path := cachePath(a.getenv, a.settings, a.opts.baseURL)
	if path == "" {
		return nil, usagef("no cache is in use: it is off (ALEXA_CACHE=off), HOME is unset, or no cookie file is chosen")
	}
	err := os.Remove(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return &result{Message: "No cache at " + path + "."}, nil
	case err != nil:
		return nil, fmt.Errorf("deleting the cache: %w", err)
	}
	return &result{Message: "Deleted " + path + "."}, nil
}
