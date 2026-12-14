package xdg

import (
	"path"
	"regexp"
	"strings"
)

// ExecArgs splits a desktop entry Exec value into arguments per the Desktop Entry spec, dropping field codes.
func ExecArgs(exec string) []string {
	exec = unescapeString(exec)
	var (
		args    []string
		cur     strings.Builder
		inArg   bool
		quoted  bool
		escaped bool
	)
	flush := func() {
		if inArg {
			args = append(args, cur.String())
		}
		cur.Reset()
		inArg = false
	}
	for _, r := range exec {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case quoted && r == '\\':
			escaped = true
		case r == '"':
			quoted = !quoted
			inArg = true
		case !quoted && (r == ' ' || r == '\t' || r == '\n'):
			flush()
		default:
			cur.WriteRune(r)
			inArg = true
		}
	}
	flush()

	out := args[:0]
	for _, arg := range args {
		if fieldCodeRE.MatchString(arg) {
			continue
		}
		out = append(out, strings.ReplaceAll(arg, "%%", "%"))
	}
	return out
}

var fieldCodeRE = regexp.MustCompile(`^%[fFuUdDnNickvm]$`)

// unescapeString applies the spec's string-value escapes (\s \n \t \r \\).
func unescapeString(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 's':
			b.WriteByte(' ')
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '\\':
			b.WriteByte('\\')
		default:
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// passThrough wrappers run the next argument as the app itself.
var passThrough = map[string]bool{
	"env": true, "nohup": true, "setsid": true, "prime-run": true, "gamemoderun": true, "mangohud": true,
}

// envValueFlags are env options whose value is a separate argument.
var envValueFlags = map[string]bool{"-u": true, "--unset": true, "-C": true, "--chdir": true}

// launcherRE matches programs that run something named elsewhere: shells, interpreters,
// runtimes, privilege and container launchers, URL openers.
var launcherRE = regexp.MustCompile(`^(?:` +
	`(?:ba|da|z|k|c|tc|fi|a)?sh|busybox|` +
	`python|pypy|perl|ruby|node|nodejs|deno|bun|java|javaw|gjs|cjs|lua|luajit|php|tclsh|wish|mono|dotnet|electron|wine|wine64|proton|` +
	`flatpak|flatpak-spawn|snap|appimage-run|appimagelauncherd?|steam|lutris|` +
	`sudo|pkexec|doas|gksu|gksudo|kdesu|kdesudo|run0|` +
	`distrobox|distrobox-enter|toolbox|podman|docker|` +
	`gtk-launch|gtk4-launch|kioclient[56]?|kde-open[56]?|xdg-open|gio|exo-open|dex|uwsm|uwsm-app|app2unit|systemd-run|` +
	`x-terminal-emulator|xdg-terminal-exec` +
	`)(?:[0-9][0-9.]*)?(?:-[0-9][0-9.]*)?$`)

// scriptExtRE matches program files named for their format, not the app.
var scriptExtRE = regexp.MustCompile(`(?i)\.(?:sh|bash|py|pl|rb|js|jar|exe|bat|appimage)$`)

// ExecProgram returns the basename of the program an Exec value starts, seeing through env-style
// wrappers. It returns "" when the program is a launcher whose name says nothing about the app,
// or when the entry opens something inside it (a positional argument such as a module, document
// or URL, or a Chromium web app) rather than the program itself.
func ExecProgram(exec string) string {
	args := ExecArgs(exec)
	for len(args) > 0 {
		name := path.Base(args[0])
		if !passThrough[name] {
			break
		}
		args = args[1:]
		for len(args) > 0 {
			arg := args[0]
			if envValueFlags[arg] {
				args = args[min(2, len(args)):]
				continue
			}
			if strings.HasPrefix(arg, "-S") || strings.HasPrefix(arg, "--split-string") {
				return ""
			}
			if strings.HasPrefix(arg, "-") || (name == "env" && strings.Contains(arg, "=")) {
				args = args[1:]
				continue
			}
			break
		}
	}
	if len(args) == 0 || args[0] == "" {
		return ""
	}
	name := path.Base(args[0])
	if name == "." || name == "/" || launcherRE.MatchString(name) || scriptExtRE.MatchString(name) {
		return ""
	}
	for _, arg := range args[1:] {
		positional := arg != "" && !strings.HasPrefix(arg, "-")
		if positional || strings.Contains(arg, "://") || strings.HasPrefix(arg, "--app-id=") || strings.HasPrefix(arg, "--app=") {
			return ""
		}
	}
	return name
}

// WindowNames lists the names an entry's windows may report as their app ID: StartupWMClass,
// its lowercase form, and the Exec program's basename.
func WindowNames(keys map[string]string) []string {
	var names []string
	add := func(n string) {
		n = strings.TrimSpace(n)
		if n != "" && !strings.ContainsAny(n, "/ \t") {
			for _, have := range names {
				if have == n {
					return
				}
			}
			names = append(names, n)
		}
	}
	if class := unescapeString(keys["StartupWMClass"]); class != "" {
		add(class)
		add(strings.ToLower(class))
	}
	add(ExecProgram(keys["Exec"]))
	return names
}
