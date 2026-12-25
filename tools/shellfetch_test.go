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
		{"find . -print0 | xargs -0 curl https://q.test", "https://q.test", true},
		{"xargs -r curl https://r.test", "https://r.test", true},
		{"sudo -E curl https://s.test", "https://s.test", true},
		{"sudo -u x curl https://t.test", "https://t.test", true},
		{"sudo --user x curl https://u.test", "https://u.test", true},
		{"command -p curl https://v.test", "https://v.test", true},
		{"command curl https://v2.test", "https://v2.test", true},
		{"nohup -- curl https://w.test", "https://w.test", true},
		{"timeout --signal KILL 5 curl https://x2.test", "https://x2.test", true},
		{"time curl https://y.test", "https://y.test", true},
		{"( curl https://z.test )", "https://z.test", true},
		{"diff <(curl https://aa.test) b", "https://aa.test", true},
		{"bash -lc 'curl https://bb.test'", "https://bb.test", true},
		{"bash -ec 'curl https://cc.test'", "https://cc.test", true},
		{"bash -c -- 'curl https://dd.test'", "https://dd.test", true},
		{"bash --norc -c 'curl https://ee.test'", "https://ee.test", true},
		{"bash <<'EOF'\ncurl https://ff.test\nEOF", "https://ff.test", true},
		{"sh <<< 'curl https://gg.test'", "https://gg.test", true},
		{"echo 'curl https://hh.test' | sh", "", true},
		{"bash script.sh", "", false},
		{"sudo -u x ls", "", false},
		{`G=api; gh $G repos/o/r`, "https://api.github.com", true},
		{`X='curl https://c.test'; bash -c "$X"`, "https://c.test", true},
		{`X='curl https://d.test'; eval "$X"`, "https://d.test", true},
		{"bash --rcfile x -c 'curl https://e.test'", "https://e.test", true},
		{"echo curl", "", false},
		{"grep -r curl .", "", false},
		{`git commit -m "add curl https://x.test"`, "", false},
		{"gh pr view 1", "https://github.com", true},
		{"gh pr view 1 --comments", "https://github.com", true},
		{"gh issue view 12", "https://github.com", true},
		{"gh issue list --label bug", "https://github.com", true},
		{"gh repo view o/r", "https://github.com", true},
		{"gh release view v1", "https://github.com", true},
		{"gh run view 9 --log", "https://github.com", true},
		{"gh pr diff 3", "https://github.com", true},
		{"gh search issues injection", "https://github.com", true},
		{"gh gist view abc", "https://github.com", true},
		{"gh pr create --fill", "", false},
		{"gh pr checkout 3", "", false},
		{"gh auth status", "", false},
		{"lynx https://p.test", "", false},
		{"go test ./...", "", false},
	} {
		origin, fetch := ShellFetch(tc.cmd)
		if origin != tc.origin || fetch != tc.fetch {
			t.Errorf("ShellFetch(%q) = %q, %v; want %q, %v", tc.cmd, origin, fetch, tc.origin, tc.fetch)
		}
	}
}
