package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/internal/assert"
)

func stampedPolicy(t *testing.T) core.ExecPolicy {
	t.Helper()
	p := policy(t)
	p.Stamps = core.NewFileStamps()
	return p
}

func readBack(t *testing.T, p core.ExecPolicy, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(p.Root, rel))
	assert.NoErr(t, err)
	return string(b)
}

const tasks = "T1 [ ]\nT2 [ ]\nT3 [ ]\n"

func TestWrite_RefusesFileChangedSinceRead(t *testing.T) {
	p := stampedPolicy(t)
	write(t, p, "TASKS.md", tasks)
	call(t, Read{}, p, `{"path":"TASKS.md"}`)
	write(t, p, "TASKS.md", "T1 [ ]\nT2 [x]\nT3 [ ]\n")

	r := call(t, Write{}, p, `{"path":"TASKS.md","content":"T1 [x]\nT2 [ ]\nT3 [ ]\n"}`)
	assert.Eq(t, r.IsError, true)
	assert.Contains(t, r.Output, "changed on disk")
	assert.Eq(t, readBack(t, p, "TASKS.md"), "T1 [ ]\nT2 [x]\nT3 [ ]\n")

	_, err := Write{}.Preview(t.Context(), p, []byte(`{"path":"TASKS.md","content":"x"}`))
	assert.Eq(t, err != nil, true)
}

func TestWrite_AllowsAfterReRead(t *testing.T) {
	p := stampedPolicy(t)
	write(t, p, "TASKS.md", tasks)
	call(t, Read{}, p, `{"path":"TASKS.md"}`)
	write(t, p, "TASKS.md", "T1 [ ]\nT2 [x]\nT3 [ ]\n")
	call(t, Read{}, p, `{"path":"TASKS.md","offset":2,"limit":1}`)

	r := call(t, Write{}, p, `{"path":"TASKS.md","content":"T1 [x]\nT2 [x]\nT3 [ ]\n"}`)
	assert.Eq(t, r.IsError, false)
}

func TestWrite_OwnWritesAndEditsAreNotStale(t *testing.T) {
	p := stampedPolicy(t)
	write(t, p, "TASKS.md", tasks)
	call(t, Read{}, p, `{"path":"TASKS.md"}`)
	assert.Eq(t, call(t, Write{}, p, `{"path":"TASKS.md","content":"a\n"}`).IsError, false)
	assert.Eq(t, call(t, Edit{}, p, `{"path":"TASKS.md","old_string":"a","new_string":"b"}`).IsError, false)
	assert.Eq(t, call(t, Write{}, p, `{"path":"TASKS.md","content":"c\n"}`).IsError, false)
	assert.Eq(t, readBack(t, p, "TASKS.md"), "c\n")
}

func TestWrite_UnseenOrUntrackedFileIsNotChecked(t *testing.T) {
	p := stampedPolicy(t)
	write(t, p, "a.txt", "old")
	assert.Eq(t, call(t, Write{}, p, `{"path":"a.txt","content":"new"}`).IsError, false)

	q := policy(t)
	write(t, q, "b.txt", "old")
	call(t, Read{}, q, `{"path":"b.txt"}`)
	write(t, q, "b.txt", "other")
	assert.Eq(t, call(t, Write{}, q, `{"path":"b.txt","content":"new"}`).IsError, false)
}

func TestEdit_AfterExternalChangeKeepsBoth(t *testing.T) {
	p := stampedPolicy(t)
	write(t, p, "TASKS.md", tasks)
	call(t, Read{}, p, `{"path":"TASKS.md"}`)
	write(t, p, "TASKS.md", "T1 [ ]\nT2 [x]\nT3 [ ]\n")

	r := call(t, Edit{}, p, `{"path":"TASKS.md","old_string":"T1 [ ]","new_string":"T1 [x]"}`)
	assert.Eq(t, r.IsError, false)
	assert.Eq(t, readBack(t, p, "TASKS.md"), "T1 [x]\nT2 [x]\nT3 [ ]\n")
	assert.Eq(t, call(t, Write{}, p, `{"path":"TASKS.md","content":"done\n"}`).IsError, false)
}

func TestWrite_RefusesStaleBeforeTheGate(t *testing.T) {
	p := stampedPolicy(t)
	write(t, p, "TASKS.md", tasks)
	assert.Eq(t, Write{}.Refuse(p, []byte(`{"path":"TASKS.md","content":"x"}`)), "")
	call(t, Read{}, p, `{"path":"TASKS.md"}`)
	assert.Eq(t, Write{}.Refuse(p, []byte(`{"path":"TASKS.md","content":"x"}`)), "")
	write(t, p, "TASKS.md", "T1 [ ]\nT2 [x]\nT3 [ ]\n")
	assert.Contains(t, Write{}.Refuse(p, []byte(`{"path":"TASKS.md","content":"x"}`)), "changed on disk")
	assert.Eq(t, Write{}.Refuse(p, []byte(`{"path":"new.txt","content":"x"}`)), "")
}
