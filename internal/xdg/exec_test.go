package xdg

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestExecArgs(t *testing.T) {
	for exec, want := range map[string][]string{
		`/usr/share/code/code --unity-launch %F`:           {"/usr/share/code/code", "--unity-launch"},
		`"/opt/My App/my-app" --flag="a b" %U`:             {"/opt/My App/my-app", "--flag=a b"},
		`app "say \"hi\"" "\$HOME" "\\\\x" 100%% %i %c %k`: {"app", `say "hi"`, "$HOME", `\x`, "100%"},

		`"app\sname" --x`: {"app name", "--x"},
		`app ""`:          {"app", ""},
		``:                nil,
	} {
		if got := ExecArgs(exec); !slices.Equal(got, want) {
			t.Errorf("ExecArgs(%q) = %q, want %q", exec, got, want)
		}
	}
}

func TestExecProgram(t *testing.T) {
	for exec, want := range map[string]string{
		`/usr/share/code/code --unity-launch %F`:                       "code",
		`code --new-window %F`:                                         "code",
		`"/opt/My App/my-app" %U`:                                      "my-app",
		`env BAMF_DESKTOP_FILE_HINT=/x.desktop GDK_BACKEND=x11 foo %U`: "foo",
		`/usr/bin/env -u WAYLAND_DISPLAY -i LANG=C /usr/bin/bar`:       "bar",
		`env gamemoderun mangohud baz`:                                 "baz",
		`env -S "foo --x"`:                                             "",
		`env FOO=1`:                                                    "",
		`flatpak run --branch=stable org.example.App @@u %U @@`:        "",
		`/usr/bin/flatpak run org.example.App`:                         "",
		`sh -c "exec foo"`:                                             "",
		`bash /opt/foo/run.sh`:                                         "",
		`python3 -m foo`:                                               "",
		`python3.12 /usr/bin/foo`:                                      "",
		`java -jar /opt/foo.jar`:                                       "",
		`electron28 /usr/lib/foo`:                                      "",
		`gjs -m /usr/share/foo/main.js`:                                "",
		`pkexec /usr/bin/gparted`:                                      "",
		`sudo foo`:                                                     "",
		`distrobox-enter -n box -- code`:                               "",
		`toolbox run code`:                                             "",
		`systemsettings kcm_proxy`:                                     "",
		`gnome-control-center wifi`:                                    "",
		`gtk-launch foo`:                                               "",
		`xdg-open https://example.com`:                                 "",
		`steam steam://rungameid/570`:                                  "",
		`/opt/google/chrome/google-chrome --profile-directory=Default --app-id=abcdef`: "",
		`/home/u/Apps/Foo-1.2-x86_64.AppImage %U`:                                      "",
		`/opt/foo/start.sh`: "",
		``:                  "",
	} {
		if got := ExecProgram(exec); got != want {
			t.Errorf("ExecProgram(%q) = %q, want %q", exec, got, want)
		}
	}
}

func TestWindowNames(t *testing.T) {
	got := WindowNames(map[string]string{
		"Exec":           "/usr/share/code/code %F",
		"StartupWMClass": "com.microsoft.VSCode",
	})
	if want := []string{"com.microsoft.VSCode", "com.microsoft.vscode", "code"}; !slices.Equal(got, want) {
		t.Fatalf("WindowNames = %q, want %q", got, want)
	}
	got = WindowNames(map[string]string{"Exec": "code %F", "StartupWMClass": "code"})
	if !slices.Equal(got, []string{"code"}) {
		t.Fatalf("WindowNames dedupe = %q", got)
	}
	if got := WindowNames(map[string]string{"StartupWMClass": "Home Assistant"}); len(got) != 0 {
		t.Fatalf("WindowNames kept a name with a space: %q", got)
	}
}

func TestVendorAppsWindowAliases(t *testing.T) {
	env, _, _, dataHome := fixtureEnv(t)
	apps := filepath.Join(dataHome, "applications")
	for name, body := range map[string]string{
		// Current VS Code RPM: entry ID, StartupWMClass and Exec all differ from Icon=.
		"com.microsoft.VSCode": "Name=Visual Studio Code\nExec=/usr/share/code/code %F\nIcon=vscode\nStartupWMClass=com.microsoft.VSCode\n",
		"code-url-handler":     "Name=Visual Studio Code - URL Handler\nExec=/usr/share/code/code --open-url %U\nIcon=vscode\nNoDisplay=true\nStartupWMClass=com.microsoft.VSCode\n",
		// Two apps share one launcher program: ambiguous, so neither gets it.
		"one":    "Exec=runner --one\nIcon=one-icon\n",
		"two":    "Exec=runner --two\nIcon=two-icon\n",
		"winone": "Exec=sameclass-a\nIcon=winone\nStartupWMClass=Shared\n",
		"wintwo": "Exec=sameclass-b\nIcon=wintwo\nStartupWMClass=Shared\n",
		// Exec program names another app's icon, an entry ID, or an iconless entry.
		"thief":     "Exec=/usr/bin/alpha\nIcon=thief-icon\n",
		"thief2":    "Exec=twin\nIcon=thief2-icon\n",
		"thief3":    "Exec=plain\nIcon=thief3-icon\n",
		"wrapped":   "Exec=env FOO=1 /usr/bin/wrapped-bin %U\nIcon=wrapped-icon\n",
		"packed":    "Exec=/usr/bin/flatpak run org.example.Packed\nIcon=org.example.Packed\n",
		"scripted":  "Exec=sh -c \"exec scripted-bin\"\nIcon=scripted-icon\n",
		"hiddenwin": "Exec=ghost-bin\nIcon=alpha\nHidden=true\n",
		"classy":    "Exec=classy\nIcon=classy-icon\nStartupWMClass=Classy\n",
		// A NoDisplay helper never claims a name alone, but still makes one ambiguous.
		"helper":   "Exec=/usr/libexec/helperd\nIcon=helper-icon\nNoDisplay=true\n",
		"blocker":  "Exec=sharedprog\nIcon=blocker-icon\nNoDisplay=true\n",
		"shownapp": "Exec=sharedprog\nIcon=shown-icon\n",
	} {
		writeFile(t, filepath.Join(apps, name+".desktop"), []byte("[Desktop Entry]\nType=Application\n"+body))
	}
	dirs := NewDirs(env)
	got := VendorApps(dirs, NewVendorIcons(dirs, nil), nil, false)

	windows := func(name string) []string {
		t.Helper()
		rec, ok := got[name]
		if !ok {
			t.Fatalf("missing app %q", name)
		}
		return rec.Windows
	}
	vscode := got["vscode"]
	if vscode == nil || !slices.Contains(vscode.Aliases, "com.microsoft.VSCode") {
		t.Fatalf("vscode aliases = %+v", vscode)
	}
	if w := windows("vscode"); !slices.Equal(w, []string{"code", "com.microsoft.vscode"}) {
		t.Fatalf("vscode windows = %q", w)
	}
	for _, name := range []string{"one-icon", "two-icon", "thief-icon", "thief2-icon", "thief3-icon", "org.example.Packed", "scripted-icon", "helper-icon", "blocker-icon", "shown-icon"} {
		if w := windows(name); len(w) != 0 {
			t.Errorf("%s windows = %q, want none", name, w)
		}
	}
	if !slices.Equal(windows("winone"), []string{"sameclass-a"}) || !slices.Equal(windows("wintwo"), []string{"sameclass-b"}) {
		t.Fatalf("a StartupWMClass two apps share must be dropped: %q %q", windows("winone"), windows("wintwo"))
	}
	if w := windows("wrapped-icon"); !slices.Equal(w, []string{"wrapped-bin"}) {
		t.Fatalf("wrapped windows = %q", w)
	}
	// Classy's lowercase class is its own entry ID, which already names it.
	if w := windows("classy-icon"); !slices.Equal(w, []string{"Classy"}) {
		t.Fatalf("classy windows = %q", w)
	}
	for name, rec := range got {
		if slices.Contains(rec.Windows, "ghost-bin") {
			t.Fatalf("%s took a hidden entry's program", name)
		}
	}
}
