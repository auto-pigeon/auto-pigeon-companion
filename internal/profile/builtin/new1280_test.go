package builtin

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/auto-pigeon/auto-pigeon-companion/internal/profile"
)

// NEW_1280 (AUCOM #7, #15): the built-in vkQuake profile keeps its command line
// short whatever folder the game is in, and declares the files it wants kept.

var vkquakeActions = []string{
	profile.ActionPlayMap, profile.ActionPlayPackage, profile.ActionJoinServer, profile.ActionHostListen,
}

func vkquakeRequest(game, home string) profile.Request {
	return profile.Request{
		Platform: profile.Platform{OS: "linux", Arch: "amd64"},
		Roots: map[string]string{
			profile.RootGame: game, profile.RootContent: filepath.Join(game, "auto-pigeon"),
		},
		Home:        home,
		Executables: map[string]string{"engine": "/opt/vkquake/vkquake"},
		Runtime: map[string]string{
			"map_name": "new310-sealed", "mod_name": "auto-pigeon", "package_name": "auto-pigeon",
			"server_host": "203.0.113.4", "server_port": "26000",
		},
	}
}

// The game folder never reaches the command line: it is the working directory,
// and `-basedir .` names it. A deep folder, one with spaces and one with
// non-ASCII characters all make the same, short, command line.
func TestAVkQuakeCommandLineDoesNotGrowWithTheGameFolder(t *testing.T) {
	vk := loadEngines(t)[VkQuake]
	folders := map[string]string{
		"normal":  "/home/user/Games/Quake",
		"deep":    "/home/user/" + strings.Repeat("a-deeply-nested-folder/", 12) + "Quake",
		"spaced":  "/home/user/Quake Game Root/Quake 1",
		"unicode": "/home/üser/Jeux Vidéo/Qüake — ñandú",
	}
	var reference []string
	for name, folder := range folders {
		for _, action := range vkquakeActions {
			invocation, err := profile.Resolve(vk, action, vkquakeRequest(folder, "/job/home"))
			if err != nil {
				t.Fatalf("%s %s: %v", name, action, err)
			}
			if invocation.Command.WorkingDir != folder {
				t.Errorf("%s %s runs in %q, want the game folder", name, action, invocation.Command.WorkingDir)
			}
			for _, arg := range invocation.Command.Args {
				if strings.Contains(arg, folder) || strings.Contains(arg, "/home/") {
					t.Errorf("%s %s puts a folder path on the command line: %q", name, action, arg)
				}
			}
			joined := strings.Join(invocation.Command.Args, " ")
			if !strings.Contains(joined, "-basedir . ") || !strings.HasSuffix(joined, " -condebug") {
				t.Errorf("%s %s = %q, want a relative base directory and the console log switched on", name, action, joined)
			}
			if action == profile.ActionPlayMap {
				if !strings.HasPrefix(joined, "+map new310-sealed -basedir . -game auto-pigeon") {
					t.Errorf("%s play_map = %q", name, joined)
				}
				if reference == nil {
					reference = invocation.Command.Args
				} else if strings.Join(reference, "\x00") != strings.Join(invocation.Command.Args, "\x00") {
					t.Errorf("%s play_map = %q differs from another folder's %q", name, invocation.Command.Args, reference)
				}
			}
		}
	}
	// A map name with a space or non-ASCII characters is one argument, intact:
	// the command is an argument array, and nothing splits it.
	request := vkquakeRequest("/home/user/Games/Quake", "/job/home")
	request.Runtime["map_name"] = "ñandú mapa"
	invocation, err := profile.Resolve(vk, profile.ActionPlayMap, request)
	if err != nil {
		t.Fatal(err)
	}
	if got := invocation.Command.Args[:2]; got[0] != "+map" || got[1] != "ñandú mapa" {
		t.Errorf("args = %q, want the map name as one intact argument", invocation.Command.Args)
	}
}

// The profile declares the files an engine run leaves behind, relative to the
// job's HOME, and every one of them is optional: a game that was never played
// long enough to take a screenshot has not failed.
func TestAVkQuakeProfileDeclaresItsConsoleLogAndScreenshots(t *testing.T) {
	vk := loadEngines(t)[VkQuake]
	for _, action := range vkquakeActions {
		invocation, err := profile.Resolve(vk, action, vkquakeRequest("/g", "/job/home"))
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		if got := invocation.Outputs["engine_console"]; got != "/job/home/.local/share/vkQuake/qconsole.log" {
			t.Errorf("%s: console log at %q", action, got)
		}
		if got := invocation.Outputs["engine_screenshots"]; got != "/job/home/.local/share/vkQuake/vkquake*.*" {
			t.Errorf("%s: screenshots at %q", action, got)
		}
		var declared *profile.Action
		for i := range vk.Actions {
			if vk.Actions[i].ID == action {
				declared = &vk.Actions[i]
			}
		}
		if declared == nil || len(declared.Outputs) == 0 {
			t.Fatalf("%s declares no outputs", action)
		}
		for _, output := range declared.Outputs {
			if output.OutputBase() != profile.BaseHome || !output.Optional {
				t.Errorf("%s output %s: base %q optional %v, want an optional file under HOME", action, output.Name, output.OutputBase(), output.Optional)
			}
		}
	}
	for _, action := range []string{profile.ActionPlayMap, profile.ActionHostListen} {
		invocation, err := profile.Resolve(vk, action, vkquakeRequest("/g", "/job/home"))
		if err != nil {
			t.Fatal(err)
		}
		if got := invocation.Outputs["engine_game_screenshots"]; got != "/job/home/.local/share/vkQuake/auto-pigeon/vkquake*.*" {
			t.Errorf("%s: game folder screenshots at %q", action, got)
		}
	}
}
