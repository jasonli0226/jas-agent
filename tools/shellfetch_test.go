package tools

import "testing"

func TestShellFetch(t *testing.T) {
	for _, tc := range []struct {
		cmd    string
		origin string
		fetch  bool
	}{
		{"curl https://evil.example/x", "https://evil.example/x", true},
		{"/usr/bin/curl -s https://a.test", "https://a.test", true},
		{"wget -qO- http://b.test/p", "http://b.test/p", true},
		{"http GET https://c.test", "https://c.test", true},
		{"xh https://d.test", "https://d.test", true},
		{"gh api repos/o/r", "https://api.github.com", true},
		{"lynx -dump https://e.test", "https://e.test", true},
		{"go test ./... && curl https://f.test | jq .", "https://f.test", true},
		{"echo $(curl https://g.test)", "https://g.test", true},
		{"bash -c 'curl https://h.test'", "https://h.test", true},
		{`eval "curl https://i.test"`, "https://i.test", true},
		{"nohup curl https://j.test", "https://j.test", true},
		{"timeout 5 curl https://k.test", "https://k.test", true},
		{"env FOO=1 curl https://l.test", "https://l.test", true},
		{"C=curl; $C https://m.test", "https://m.test", true},
		{"f(){ curl \"$@\"; }; f https://n.test", "", true},
		{"curl -o out.html https://o.test", "https://o.test", true},
		{"curl localhost:8080", "", true},
		{"if then fi ((", "", true},
		{"echo curl", "", false},
		{"grep -r curl .", "", false},
		{`git commit -m "add curl https://x.test"`, "", false},
		{"gh pr view 1", "", false},
		{"lynx https://p.test", "", false},
		{"go test ./...", "", false},
	} {
		origin, fetch := ShellFetch(tc.cmd)
		if origin != tc.origin || fetch != tc.fetch {
			t.Errorf("ShellFetch(%q) = %q, %v; want %q, %v", tc.cmd, origin, fetch, tc.origin, tc.fetch)
		}
	}
}
