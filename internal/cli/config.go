package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// config is ~/.config/alexa-cli/config.json. Every field is optional, and a
// missing file is the same as an empty one.
//
//	{
//	  "default": "home",
//	  "profiles": {
//	    "home": {"domain": "amazon.com", "echo": "Kitchen Echo"},
//	    "uk":   {"domain": "amazon.co.uk", "cookies": "~/uk.cookies.txt"}
//	  },
//	  "echo": "Office Echo",
//	  "routines": {"bedtime": [ ...steps... ]}
//	}
type config struct {
	// Default names the profile used when neither --profile nor
	// ALEXA_PROFILE is set.
	Default  string             `json:"default,omitempty"`
	Profiles map[string]profile `json:"profiles,omitempty"`
	// Echo is the default Echo for do, speak, announce, volume, routines
	// run and skills open when no profile sets one.
	Echo string `json:"echo,omitempty"`
	// Routines holds routines the tool stores itself: each name maps to a
	// list of steps that alexa run carries out. A step stays raw JSON here
	// and is parsed by parseSteps when the routine runs, so a bad step in
	// one routine does not stop the file from loading.
	Routines map[string][]json.RawMessage `json:"routines,omitempty"`
}

// profile is one account.
type profile struct {
	Domain string `json:"domain,omitempty"`
	// Cookies is the cookie file. "~/" means the home directory, and a
	// relative path is relative to the config file's directory. Empty means
	// ~/.config/alexa-cli/cookies-<profile name>.txt.
	Cookies string `json:"cookies,omitempty"`
	// Echo is this account's default Echo, a name or serial number.
	Echo string `json:"echo,omitempty"`
}

// configDir is ~/.config/alexa-cli, or "" when HOME is unset.
func configDir(getenv func(string) string) string {
	home := getenv("HOME")
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "alexa-cli")
}

// loadConfig reads the config file. A missing file is an empty config.
func loadConfig(getenv func(string) string) (*config, string, error) {
	dir := configDir(getenv)
	if dir == "" {
		return &config{}, "", nil
	}
	path := filepath.Join(dir, "config.json")
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &config{}, path, nil
	}
	if err != nil {
		return nil, path, usagef("reading %s: %v", path, err)
	}
	var c config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, path, usagef("%s is not valid: %v", path, err)
	}
	return &c, path, nil
}

// settings are the account a command uses, after applying the precedence
// flag > environment > profile > built-in default.
type settings struct {
	// profile is the selected profile's name, or "" for none.
	profile string
	domain  string
	// cookiesPath is the cookie file, or "" when HOME is unset and nothing
	// names one.
	cookiesPath string
	// cookiesDefault is true when cookiesPath came from a profile or the
	// built-in default rather than --cookies or ALEXA_COOKIES_FILE; a
	// missing default file is not an error when --cookie gives cookies.
	cookiesDefault bool
	// echo is the default Echo: the profile's, else the config's.
	echo string
	// routines are the stored routines from the config file.
	routines map[string][]json.RawMessage
	// configPath is the config file, for messages.
	configPath string
}

// resolveSettings picks the profile, domain and cookie file.
func resolveSettings(o *options, getenv func(string) string) (settings, error) {
	cfg, cfgPath, err := loadConfig(getenv)
	if err != nil {
		return settings{}, err
	}
	var s settings
	name, from := o.profile, "--profile"
	if name == "" {
		name, from = getenv("ALEXA_PROFILE"), "ALEXA_PROFILE"
	}
	if name == "" {
		name, from = cfg.Default, `"default" in `+cfgPath
	}
	var p profile
	if name != "" {
		var ok bool
		if p, ok = cfg.Profiles[name]; !ok {
			names := make([]string, 0, len(cfg.Profiles))
			for n := range cfg.Profiles {
				names = append(names, n)
			}
			sort.Strings(names)
			known := "it has no profiles"
			if len(names) > 0 {
				known = "its profiles are " + strings.Join(names, ", ")
			}
			if cfgPath == "" {
				cfgPath = "~/.config/alexa-cli/config.json"
			}
			return settings{}, usagef("profile %q (from %s) is not in %s; %s", name, from, cfgPath, known)
		}
		s.profile = name
	}

	s.echo = firstNonEmpty(p.Echo, cfg.Echo)
	s.routines, s.configPath = cfg.Routines, cfgPath
	s.domain = firstNonEmpty(o.domain, getenv("ALEXA_DOMAIN"), p.Domain, "amazon.com")
	s.domain = strings.TrimPrefix(s.domain, ".")

	switch {
	case o.cookies != "":
		s.cookiesPath = o.cookies
	case getenv("ALEXA_COOKIES_FILE") != "":
		s.cookiesPath = getenv("ALEXA_COOKIES_FILE")
	case p.Cookies != "":
		s.cookiesPath, s.cookiesDefault = expandPath(p.Cookies, getenv("HOME"), filepath.Dir(cfgPath)), true
	case s.profile != "":
		if dir := configDir(getenv); dir != "" {
			s.cookiesPath, s.cookiesDefault = filepath.Join(dir, "cookies-"+s.profile+".txt"), true
		}
	default:
		s.cookiesPath = defaultCookiesPath(getenv)
		s.cookiesDefault = s.cookiesPath != ""
	}
	return s, nil
}

// expandPath turns "~/x" into home/x and a relative path into one under
// base.
func expandPath(p, home, base string) string {
	if strings.HasPrefix(p, "~/") && home != "" {
		return filepath.Join(home, p[2:])
	}
	if !filepath.IsAbs(p) && base != "" {
		return filepath.Join(base, p)
	}
	return p
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// profileFlag is " --profile NAME" when a profile is selected, for commands
// printed in messages.
func (s settings) profileFlag() string {
	if s.profile == "" {
		return ""
	}
	return fmt.Sprintf(" --profile %s", s.profile)
}
