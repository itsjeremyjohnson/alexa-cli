package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// now is the clock used for cookie expiry; tests replace it.
var now = time.Now

// importedCookieLifetime is the expiry written for imported cookies. The
// cURL text carries no expiry, so this is a stand-in; Amazon decides when the
// session really ends.
const importedCookieLifetime = 30 * 24 * time.Hour

// maxCurlBytes bounds what cookies import reads from standard input.
const maxCurlBytes = 1 << 20

// defaultCookiesPath is where cookies import writes, and where other commands
// read, when neither --cookies/--out nor ALEXA_COOKIES_FILE is given. It is
// "" when HOME is unset.
func defaultCookiesPath(getenv func(string) string) string {
	home := getenv("HOME")
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "alexa-cli", "cookies.txt")
}

type namedCookie struct{ name, value string }

// runCookiesImport reads one "Copy as cURL (bash)" request from stdin and
// writes its cookies as a Netscape cookies.txt. It makes no network request.
func runCookiesImport(a *app, _ []string) (*result, error) {
	if f, ok := a.stdin.(*os.File); ok {
		if st, err := f.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 {
			return nil, usagef("standard input is a terminal; pipe the copied request in, for example: pbpaste | alexa cookies import")
		}
	}
	raw, err := io.ReadAll(io.LimitReader(a.stdin, maxCurlBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading standard input: %w", err)
	}
	if len(raw) > maxCurlBytes {
		return nil, fmt.Errorf("input is larger than %d KiB; paste one request only", maxCurlBytes>>10)
	}
	cookies, err := cookiesFromCurl(string(raw))
	// Register values before anything, including an error, is printed.
	vals := make([]string, 0, len(cookies))
	for _, c := range cookies {
		vals = append(vals, c.value)
	}
	a.secrets.set(append(earlySecrets(a.opts, a.getenv), vals...))
	if err != nil {
		return nil, err
	}
	if len(cookies) == 0 {
		return nil, errors.New("no cookies in the input")
	}

	// --out, else the file the other commands would read: --cookies,
	// ALEXA_COOKIES_FILE, the profile's file or the default.
	path := firstNonEmpty(a.opts.out, a.settings.cookiesPath)
	if path == "" {
		return nil, usagef("cannot find the home directory; pass --out FILE")
	}
	if err := writeCookieFile(path, a.settings.domain, cookies); err != nil {
		return nil, err
	}

	names := make([]string, len(cookies))
	has := map[string]bool{}
	for i, c := range cookies {
		names[i] = c.name
		has[c.name] = true
	}
	fmt.Fprintf(a.stdout, "Wrote %d cookies to %s\nNames: %s\n", len(cookies), path, strings.Join(names, ", "))
	if a.settings.profile != "" {
		fmt.Fprintf(a.stdout, "Profile: %s (%s)\n", a.settings.profile, a.settings.domain)
	}
	if !has["session-id"] {
		fmt.Fprintln(a.stderr, "warning: no session-id cookie; Amazon will probably not accept this session")
	}
	if !has["csrf"] {
		fmt.Fprintln(a.stderr, "warning: no csrf cookie; every command except endpoints, auth status, routines list and devices list --alexa will refuse to run")
	}
	return nil, nil
}

// cookiesFromCurl extracts cookies from -b/--cookie arguments and Cookie
// headers. A csrf header becomes the csrf cookie when no csrf cookie is
// present. The result is sorted by name; a later value for the same name
// wins.
func cookiesFromCurl(text string) ([]namedCookie, error) {
	words, err := shellWords(text)
	if err != nil {
		return nil, err
	}
	byName := map[string]string{}
	csrfHeader := ""
	add := func(list string) error {
		for _, part := range strings.Split(list, ";") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			name, value, _ := strings.Cut(part, "=")
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			if strings.ContainsAny(name+value, "\t\r\n") {
				return fmt.Errorf("cookie %q contains a tab or line break and cannot be written", name)
			}
			byName[name] = value
		}
		return nil
	}
	for i := 0; i < len(words); i++ {
		w := words[i]
		var arg string
		switch {
		case w == "-b" || w == "--cookie" || w == "-H" || w == "--header":
			if i+1 >= len(words) {
				continue
			}
			i++
			arg = words[i]
		case strings.HasPrefix(w, "--cookie="), strings.HasPrefix(w, "--header="):
			_, arg, _ = strings.Cut(w, "=")
		default:
			continue
		}
		if w == "-b" || strings.HasPrefix(w, "--cookie") {
			if err := add(arg); err != nil {
				return nil, err
			}
			continue
		}
		name, value, ok := strings.Cut(arg, ":")
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "cookie":
			if err := add(value); err != nil {
				return nil, err
			}
		case "csrf":
			csrfHeader = strings.TrimSpace(value)
		}
	}
	if _, ok := byName["csrf"]; !ok && csrfHeader != "" {
		if err := add("csrf=" + csrfHeader); err != nil {
			return nil, err
		}
	}
	out := make([]namedCookie, 0, len(byName))
	for n, v := range byName {
		out = append(out, namedCookie{n, v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

// shellWords splits bash text into words: single quotes are literal, $'...'
// takes C-style escapes, double quotes allow \" \\ \$ \` and a backslash
// line continuation, and an unquoted backslash escapes the next character
// (a backslash-newline joins lines).
func shellWords(s string) ([]string, error) {
	var words []string
	var cur strings.Builder
	inWord := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		case c == '\\':
			inWord = true
			if i+1 < len(s) {
				i++
				if s[i] == '\n' {
					if cur.Len() == 0 {
						inWord = false
					}
					continue
				}
				if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
					i++
					if cur.Len() == 0 {
						inWord = false
					}
					continue
				}
				cur.WriteByte(s[i])
			}
		case c == '\'':
			inWord = true
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return nil, errors.New("the input has an unclosed single quote; copy the request again")
			}
			cur.WriteString(s[i+1 : i+1+end])
			i += end + 1
		case c == '$' && i+1 < len(s) && s[i+1] == '\'':
			inWord = true
			i += 2
			for ; i < len(s) && s[i] != '\''; i++ {
				if s[i] != '\\' || i+1 >= len(s) {
					cur.WriteByte(s[i])
					continue
				}
				i++
				switch s[i] {
				case 'n':
					cur.WriteByte('\n')
				case 't':
					cur.WriteByte('\t')
				case 'r':
					cur.WriteByte('\r')
				default:
					cur.WriteByte(s[i])
				}
			}
			if i >= len(s) {
				return nil, errors.New("the input has an unclosed $'...' quote; copy the request again")
			}
		case c == '"':
			inWord = true
			i++
			for ; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' && i+1 < len(s) {
					switch s[i+1] {
					case '"', '\\', '$', '`':
						i++
						cur.WriteByte(s[i])
						continue
					case '\n':
						i++
						continue
					}
				}
				cur.WriteByte(s[i])
			}
			if i >= len(s) {
				return nil, errors.New("the input has an unclosed double quote; copy the request again")
			}
		default:
			inWord = true
			cur.WriteByte(c)
		}
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words, nil
}

// writeCookieFile writes cookies as a Netscape cookies.txt for .<domain>,
// with writePrivateFile.
func writeCookieFile(path, domain string, cookies []namedCookie) error {
	if st, err := os.Lstat(path); err == nil && !st.Mode().IsRegular() {
		return fmt.Errorf("%s exists and is not a regular file; choose another --out", path)
	}
	var b strings.Builder
	b.WriteString("# Netscape HTTP Cookie File\n# Written by alexa cookies import. This file is a whole Amazon session; keep it private.\n")
	exp := now().Add(importedCookieLifetime).Unix()
	for _, c := range cookies {
		fmt.Fprintf(&b, ".%s\tTRUE\t/\tTRUE\t%d\t%s\t%s\n", domain, exp, c.name, c.value)
	}
	if err := writePrivateFile(path, []byte(b.String())); err != nil {
		return fmt.Errorf("writing cookies file: %w", err)
	}
	return nil
}

// writePrivateFile writes data to path with mode 0600. Missing parent
// directories are created with mode 0700. The data goes to a 0600 temporary
// file in the same directory, which is renamed over path, so a failed or
// interrupted write leaves any previous file whole.
func writePrivateFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := mkdirPrivate(dir); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".alexa-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // no-op after a successful rename
	// CreateTemp's 0600 is narrowed by the umask; set it exactly.
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return fmt.Errorf("setting mode 0600 on %s: %w", path, err)
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// mkdirPrivate creates dir and any missing parents with mode 0700. Existing
// directories are left as they are.
func mkdirPrivate(dir string) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	if err := mkdirPrivate(filepath.Dir(dir)); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("setting mode 0700 on %s: %w", dir, err)
	}
	return nil
}
