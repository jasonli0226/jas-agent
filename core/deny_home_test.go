package core

import (
	"path/filepath"
	"testing"
)

// homeCredentialStores are the floor's single files and folders in $HOME
// beyond ~/.ssh, ~/.aws and the jas home.
var homeCredentialStores = []string{
	".netrc", "_netrc", ".git-credentials", ".config/gh/hosts.yml", "AppData/Roaming/GitHub CLI/hosts.yml", ".gnupg/pubring.kbx",
	".kube/config", ".docker/config.json", ".config/gcloud/credentials.db", "AppData/Roaming/gcloud/credentials.db",
	".azure/msal_token_cache.json", ".bash_history", ".zsh_history",
	".local/share/fish/fish_history",
}

func TestDenyFloor_HomeCredentialStores(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	p := ExecPolicy{Root: home}
	for _, rel := range homeCredentialStores {
		if !p.Denied(filepath.Join(home, filepath.FromSlash(rel))) {
			t.Errorf("%s: not denied", rel)
		}
		if !p.DeniedToken("~/" + rel) {
			t.Errorf("~/%s: not denied as a shell word", rel)
		}
	}
	for _, rel := range []string{".config/nvim/init.lua", ".docker/daemon.json", ".local/share/fish/other"} {
		if p.Denied(filepath.Join(home, filepath.FromSlash(rel))) {
			t.Errorf("%s: denied, want allowed", rel)
		}
	}
}
