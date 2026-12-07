package cli

import (
	"fmt"
	"sort"
	"strings"
)

// Completion scripts. Each asks the hidden __complete command for
// candidates, one per line, given the words typed so far with the current
// (possibly empty) word last.

const bashCompletion = `# bash completion for alexa. Load with: source <(alexa completion bash)
_alexa() {
  local IFS=$'\n'
  COMPREPLY=($(alexa __complete "${COMP_WORDS[@]:1:COMP_CWORD}" 2>/dev/null))
  compopt -o filenames 2>/dev/null
}
complete -F _alexa alexa
`

const zshCompletion = `#compdef alexa
# zsh completion for alexa. Save as _alexa in a directory on $fpath, or load
# with: source <(alexa completion zsh)
_alexa() {
  local -a reply
  reply=("${(@f)$(alexa __complete "${(@)words[2,CURRENT]}" 2>/dev/null)}")
  reply=("${(@)reply:#}")
  compadd -- "${(@)reply}"
}
if [[ "${funcstack[1]}" == "_alexa" ]]; then
  _alexa "$@"
else
  compdef _alexa alexa
fi
`

const fishCompletion = `# fish completion for alexa. Save as ~/.config/fish/completions/alexa.fish
complete -c alexa -f -a '(alexa __complete (commandline -opc)[2..-1] (commandline -ct) 2>/dev/null)'
`

func runCompletion(a *app, args []string) (*result, error) {
	switch args[0] {
	case "bash":
		fmt.Fprint(a.stdout, bashCompletion)
	case "zsh":
		fmt.Fprint(a.stdout, zshCompletion)
	case "fish":
		fmt.Fprint(a.stdout, fishCompletion)
	default:
		return nil, usagef("completion supports bash, zsh and fish, not %q", args[0])
	}
	return nil, nil
}

// runComplete prints the completions for words, the command line after
// "alexa" with the word being completed last. Device and group names come
// from the cache file only: it sends no request and reads no cookie.
func runComplete(a *app, words []string) (*result, error) {
	if len(words) == 0 {
		words = []string{""}
	}
	cur := strings.TrimLeft(words[len(words)-1], `'"`)
	prev := words[:len(words)-1]
	// The words so far set the profile and cookie file the cache is keyed
	// by; a parse error only means the line is incomplete.
	o, _ := parseArgs(prev)
	if o == nil {
		o = &options{}
	}
	var out []string
	if n := len(prev); n > 0 {
		if f, ok := flagsByName[strings.TrimPrefix(strings.TrimPrefix(prev[n-1], "-"), "-")]; ok && f.Value != "" && !strings.Contains(prev[n-1], "=") {
			a.printMatches(valueCompletions(f.Name, a.getenv), cur)
			return nil, nil
		}
		if s, ok := shortFlags[strings.TrimPrefix(prev[n-1], "-")]; ok && len(prev[n-1]) == 2 {
			a.printMatches(valueCompletions(s, a.getenv), cur)
			return nil, nil
		}
	}
	cmd, found := findCommand(o.args)
	if strings.HasPrefix(cur, "-") {
		fs := globalFlags
		if found {
			fs = append(append([]flagSpec(nil), globalFlags...), cmd.flags()...)
		}
		for _, f := range fs {
			out = append(out, "--"+f.Name)
		}
		a.printMatches(out, cur)
		return nil, nil
	}
	if len(o.args) > 0 && o.args[0] == "help" {
		if len(o.args) == 1 {
			for _, t := range topics {
				out = append(out, t.name)
			}
			out = append(out, nextWords(nil)...)
		}
		a.printMatches(out, cur)
		return nil, nil
	}
	if !found {
		out = nextWords(o.args)
		if len(o.args) == 0 {
			out = append(out, "help")
		}
		a.printMatches(out, cur)
		return nil, nil
	}
	switch cmd.argKind(len(o.args) - len(cmd.Path)) {
	case "group":
		out = a.cachedNames(o, true)
	case "device":
		out = a.cachedNames(o, false)
	}
	if cmd.name() == "completion" && len(o.args) == len(cmd.Path) {
		out = []string{"bash", "zsh", "fish"}
	}
	a.printMatches(out, cur)
	return nil, nil
}

// nextWords are the words that can follow typed on the way to a command.
func nextWords(typed []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, c := range commands {
		if c.Hidden || len(c.Path) <= len(typed) || !equal(c.Path[:len(typed)], typed) {
			continue
		}
		if w := c.Path[len(typed)]; !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}

// valueCompletions are the values a flag can take, where they are known.
func valueCompletions(flag string, getenv func(string) string) []string {
	switch flag {
	case "output":
		return outputFormats
	case "profile":
		cfg, _, err := loadConfig(getenv)
		if err != nil {
			return nil
		}
		var names []string
		for n := range cfg.Profiles {
			names = append(names, n)
		}
		sort.Strings(names)
		return names
	}
	return nil
}

// cachedNames are the group names, or the device names, in the cache for
// the account o selects.
func (a *app) cachedNames(o *options, groups bool) []string {
	s, err := resolveSettings(o, a.getenv)
	if err != nil {
		return nil
	}
	path := cachePath(a.getenv, s, o.baseURL)
	if path == "" {
		return nil
	}
	snap := fileCache{path}.Load()
	var names []string
	if groups {
		for _, g := range snap.Groups {
			names = append(names, g.Name)
		}
	} else {
		for _, e := range snap.Endpoints {
			names = append(names, e.Name)
		}
		for _, d := range snap.AlexaDevices {
			names = append(names, d.AccountName)
		}
	}
	sort.Strings(names)
	return dedupeNonEmpty(names)
}

func dedupeNonEmpty(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// printMatches prints the candidates that start with prefix, ignoring case.
func (a *app) printMatches(cands []string, prefix string) {
	low := strings.ToLower(prefix)
	for _, c := range cands {
		if strings.HasPrefix(strings.ToLower(c), low) {
			fmt.Fprintln(a.stdout, c)
		}
	}
}
