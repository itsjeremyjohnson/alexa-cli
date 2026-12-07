package alexa

import (
	"bufio"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// Cookie is one browser cookie. Expires is a Unix time; 0 marks a session
// cookie, which is always kept.
type Cookie struct {
	Domain  string
	Path    string
	Name    string
	Value   string
	Expires int64
}

// maxExpiry is the largest expiry accepted, far past any real cookie (year
// 5138) and well inside int64.
const maxExpiry = 1e11

// ParseCookieFile reads a Netscape-format cookies.txt as exported by browser
// extensions. Lines starting with "#HttpOnly_" are cookie lines; other "#"
// lines are comments. Errors name the line number but never its content.
func ParseCookieFile(r io.Reader) ([]Cookie, error) {
	var out []Cookie
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.HasPrefix(line, "#HttpOnly_") {
			line = strings.TrimPrefix(line, "#HttpOnly_")
		} else if strings.HasPrefix(line, "#") || strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) < 7 {
			f = strings.Fields(line)
		}
		if len(f) < 6 {
			return nil, fmt.Errorf("cookies file line %d: expected 7 tab-separated fields", n)
		}
		exp, err := strconv.ParseFloat(strings.TrimSpace(f[4]), 64)
		if err != nil {
			return nil, fmt.Errorf("cookies file line %d: expiry is not a number", n)
		}
		// Converting NaN, an infinity or a value beyond int64 to int64 gives
		// an implementation-defined result, so those are refused.
		if math.IsNaN(exp) || exp < -maxExpiry || exp > maxExpiry {
			return nil, fmt.Errorf("cookies file line %d: expiry is not a valid Unix time", n)
		}
		c := Cookie{Domain: f[0], Path: f[2], Expires: int64(exp), Name: f[5]}
		if len(f) >= 7 {
			c.Value = strings.Join(f[6:], "\t")
		}
		out = append(out, c)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("reading cookies file: %w", err)
	}
	return out, nil
}

// selectCookies keeps the unexpired cookies that belong to domain
// (for example "amazon.com"): an exact match, a leading-dot match, or any
// subdomain of it.
func selectCookies(cookies []Cookie, domain string, now time.Time) []Cookie {
	domain = strings.ToLower(strings.TrimPrefix(domain, "."))
	var out []Cookie
	for _, c := range cookies {
		d := strings.ToLower(strings.TrimPrefix(c.Domain, "."))
		if d != domain && !strings.HasSuffix(d, "."+domain) {
			continue
		}
		if c.Expires != 0 && c.Expires <= now.Unix() {
			continue
		}
		out = append(out, c)
	}
	return out
}

// CookieMeta describes a cookie the client sends, without its value.
type CookieMeta struct {
	Name string
	// Expires is a Unix time; 0 marks a session cookie.
	Expires int64
}

// Cookies lists the cookies the client sends, without their values.
func (c *Client) Cookies() []CookieMeta {
	out := make([]CookieMeta, 0, len(c.cookies))
	for _, ck := range c.cookies {
		out = append(out, CookieMeta{Name: ck.Name, Expires: ck.Expires})
	}
	return out
}
