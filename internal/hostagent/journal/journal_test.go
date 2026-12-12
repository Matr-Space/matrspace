/*
Copyright 2026 The MatrSpace Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package journal_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"matrspace.com/matrspace/internal/hostagent/journal"
	"matrspace.com/matrspace/internal/hostagent/state"
)

// clock 是每次调用前进 1 秒的假时钟。
func clock() func() time.Time {
	var n atomic.Int64
	return func() time.Time {
		return time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC).Add(time.Duration(n.Add(1)) * time.Second)
	}
}

func open(t *testing.T, dir string, o journal.Options) *journal.Journal {
	t.Helper()
	if o.Now == nil {
		o.Now = clock()
	}
	j, err := journal.Open(dir, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = j.Close() })
	return j
}

func appendN(t *testing.T, j *journal.Journal, n int) []journal.Checkpoint {
	t.Helper()
	var out []journal.Checkpoint
	for i := range n {
		cp, err := j.Append(journal.EventFileWrite, journal.FileChange{
			Path: "/etc/kubernetes/manifests/kube-vip.yaml", Digest: "sha256:" + strings.Repeat("a", 64), Mode: "0600",
			Op: "Bootstrap#" + string(rune('0'+i%10)),
		})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, cp)
	}
	return out
}

func verify(t *testing.T, dir string, cp *journal.Checkpoint) *journal.Report {
	t.Helper()
	return verifyWith(t, dir, cp, journal.Options{})
}

// verifyWith 按写入时的大小上限校验。
func verifyWith(t *testing.T, dir string, cp *journal.Checkpoint, o journal.Options) *journal.Report {
	t.Helper()
	rep, err := journal.Verify(dir, cp, journal.VerifyOptions{MaxFileBytes: o.MaxFileBytes, MaxTotalBytes: o.MaxTotalBytes})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func mustOK(t *testing.T, rep *journal.Report) {
	t.Helper()
	if !rep.OK() {
		t.Fatalf("日志应当可信：%+v", rep.Problems)
	}
}

// readLines 读出 dir 里全部日志行（按文件编号），每行不含换行。
func readLines(t *testing.T, dir string) (files []string, lines [][][]byte) {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(dir, "*.log"))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(names)
	for _, n := range names {
		b, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		var ls [][]byte
		for _, l := range bytes.Split(bytes.TrimSuffix(b, []byte("\n")), []byte("\n")) {
			if len(l) > 0 {
				ls = append(ls, l)
			}
		}
		files = append(files, n)
		lines = append(lines, ls)
	}
	return files, lines
}

func writeLines(t *testing.T, path string, lines [][]byte) {
	t.Helper()
	var b bytes.Buffer
	for _, l := range lines {
		b.Write(l)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// refHash 是哈希公式的独立实现：从原行里按字符串去掉 ,"prev":"…"，再对 prev ‖ 余下的字节取 SHA-256。
// 它不经过 journal 包的编码，所以能钉住“去掉 prev 的规范 JSON”这一定义。
func refHash(t *testing.T, line []byte) (prev, hash string) {
	t.Helper()
	var r struct {
		Prev string `json:"prev"`
	}
	if err := json.Unmarshal(line, &r); err != nil {
		t.Fatal(err)
	}
	field := []byte(`,"prev":"` + r.Prev + `"`)
	if bytes.Count(line, field) != 1 {
		t.Fatalf("行里找不到唯一的 prev 字段：%s", line)
	}
	rest := bytes.Replace(line, field, nil, 1)
	sum := sha256.Sum256(append([]byte(r.Prev), rest...))
	return r.Prev, "sha256:" + hex.EncodeToString(sum[:])
}

// rechain 模拟本机 root：改掉第 k 条（全局从 0 起）记录，再从那里往后重算整条链。
func rechain(t *testing.T, dir string, k int, mutate func([]byte) []byte) {
	t.Helper()
	files, lines := readLines(t, dir)
	idx, hash := 0, ""
	for fi := range lines {
		for li := range lines[fi] {
			l := lines[fi][li]
			if idx == k {
				l = mutate(l)
			}
			if idx > k {
				p, _ := refHash(t, l)
				l = bytes.Replace(l, []byte(`"prev":"`+p+`"`), []byte(`"prev":"`+hash+`"`), 1)
			}
			lines[fi][li] = l
			_, hash = refHash(t, l)
			idx++
		}
		writeLines(t, files[fi], lines[fi])
	}
}

func TestAppendAndVerify(t *testing.T) {
	dir := filepath.Join(t.TempDir(), journal.DirName)
	j := open(t, dir, journal.Options{})
	if h, err := j.Head(); err != nil || h != (journal.Checkpoint{Seq: 0, Hash: journal.GenesisHash}) {
		t.Fatalf("空日志的链头 %+v, %v", h, err)
	}
	ep := state.EpochRef{Sequence: 1, ID: "0123456789ab"}
	op := journal.Op{TaskUID: "1d4f0c1e-1111-4222-8333-944455556666", Epoch: &ep, Sequence: 3, Type: "Reset", Semantics: "Reclaim",
		Preconditions: &state.Binding{ClusterID: "prod-1", MachineUID: "m-1", NodeName: "node-a"},
		Origin:        &journal.Origin{Kind: "HostAction", Name: "reclaim-host07", UID: "u-1"}}
	events := []struct {
		ev   journal.Event
		data any
	}{
		{journal.EventOpStart, journal.OpStart{Op: op, PreconditionCheck: "binding", StartTime: time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)}},
		{journal.EventFileDelete, journal.FileChange{Path: "/var/lib/cilium", Op: "Reset#3"}},
		{journal.EventNetRule, journal.NetRule{Action: "delete", Kind: "iptables-chain", Name: "CILIUM_FORWARD", Op: "Reset#3"}},
		{journal.EventBinding, journal.BindingChange{Action: journal.BindingCleared, Binding: op.Preconditions, Op: "Reset#3"}},
		{journal.EventOpEnd, journal.OpEnd{Op: op, Phase: "Succeeded", Summary: "<residue: none> & done"}},
		{journal.EventReject, journal.Reject{Op: journal.Op{Sequence: 3, Type: "Reset"}, Reason: "SequenceRegressed"}},
		{journal.EventIdentity, journal.Identity{Kind: journal.IdentityRenewed, Detail: map[string]string{"notAfter": "2027-01-11T08:00:00Z"}}},
		{journal.EventAdmin, journal.Admin{Command: "allow-downgrade", Detail: map[string]string{"to": "v0.3.0-beta.1"}}},
		{journal.EventIdentity, nil},
	}
	var last journal.Checkpoint
	for i, e := range events {
		cp, err := j.Append(e.ev, e.data)
		if err != nil {
			t.Fatalf("%s: %v", e.ev, err)
		}
		if cp.Seq != int64(i+1) {
			t.Fatalf("序号 %d，应为 %d", cp.Seq, i+1)
		}
		last = cp
	}
	if h, err := j.Head(); err != nil || h != last {
		t.Fatalf("链头 %+v，应为最后一条 %+v（%v）", h, last, err)
	}

	// 第一条从创世哈希起；每条的哈希与独立实现一致，后一条的 prev 是前一条的哈希。
	_, lines := readLines(t, dir)
	if len(lines) != 1 || len(lines[0]) != len(events) {
		t.Fatalf("文件与行数不对：%d 个文件", len(lines))
	}
	want := journal.GenesisHash
	var hash string
	for i, l := range lines[0] {
		var prev string
		prev, hash = refHash(t, l)
		if prev != want {
			t.Fatalf("第 %d 条的 prev %s，应为 %s", i+1, prev, want)
		}
		want = hash
	}
	if hash != last.Hash {
		t.Fatalf("最后一条的哈希 %s，Append 返回 %s", hash, last.Hash)
	}
	// data 里的 HTML 字符按规范 JSON 转义；nil 写成 {}。
	if !bytes.Contains(lines[0][4], []byte(`\u003cresidue: none\u003e \u0026 done`)) || !bytes.HasSuffix(lines[0][8], []byte(`"data":{}}`)) {
		t.Fatalf("data 的编码不对：%s / %s", lines[0][4], lines[0][8])
	}

	rep := verify(t, dir, &last)
	mustOK(t, rep)
	if rep.Checkpoint != journal.CheckpointMatched || rep.Records != int64(len(events)) || rep.First.Seq != 1 || rep.Last != last {
		t.Fatalf("报告 %+v", rep)
	}
	if st, err := os.Stat(filepath.Join(dir, "000001.log")); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("日志文件权限 %v, %v", st, err)
	}
	if st, err := os.Stat(dir); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("日志目录权限 %v, %v", st, err)
	}
	// 重新打开从盘上接着写。
	j2 := open(t, dir, journal.Options{})
	cp, err := j2.Append(journal.EventOpStart, journal.OpStart{Op: journal.Op{Sequence: 4, Type: "Preflight"}})
	if err != nil || cp.Seq != last.Seq+1 {
		t.Fatalf("重新打开后 %+v, %v", cp, err)
	}
	mustOK(t, verify(t, dir, &cp))
}

func TestAppendRejects(t *testing.T) {
	j := open(t, t.TempDir(), journal.Options{})
	for _, tc := range []struct {
		name string
		ev   journal.Event
		data any
		want error
	}{
		{"保留的事件", journal.EventTruncated, nil, journal.ErrReservedEvent},
		{"未知事件", journal.Event("op.started"), nil, journal.ErrUnknownEvent},
		{"data 不是对象", journal.EventAdmin, "text", nil},
		{"data 是数组", journal.EventAdmin, []int{1}, nil},
		{"data 编码失败", journal.EventAdmin, map[string]any{"f": func() {}}, nil},
		{"记录过大", journal.EventAdmin, journal.Admin{Command: strings.Repeat("x", journal.MaxRecordBytes)}, journal.ErrRecordTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := j.Append(tc.ev, tc.data)
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("应被拒绝（%v）：%v", tc.want, err)
			}
		})
	}
	if h, _ := j.Head(); h.Seq != 0 {
		t.Fatalf("被拒绝的记录不应落盘：%+v", h)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := j.Append(journal.EventAdmin, nil); !errors.Is(err, journal.ErrClosed) {
		t.Fatalf("关闭后应报 ErrClosed：%v", err)
	}
}

// TestTamper：中间被改、被删、被回滚、写法被改，以及从改动点重算整条链，各自怎样被发现。
func TestTamper(t *testing.T) {
	setup := func(t *testing.T) (string, []journal.Checkpoint) {
		dir := t.TempDir()
		j := open(t, dir, journal.Options{})
		return dir, appendN(t, j, 6)
	}
	editData := func(l []byte) []byte {
		return bytes.Replace(l, []byte(`"path":"/etc/kubernetes/manifests/kube-vip.yaml"`), []byte(`"path":"/etc/innocent"`), 1)
	}

	t.Run("改中间一条不重算", func(t *testing.T) {
		dir, _ := setup(t)
		files, lines := readLines(t, dir)
		lines[0][2] = editData(lines[0][2])
		writeLines(t, files[0], lines[0])
		rep := verify(t, dir, nil)
		if rep.OK() || rep.Problems[0].Seq != 4 || !strings.Contains(rep.Problems[0].Reason, "chain break") {
			t.Fatalf("应在第 4 条报链断开：%+v", rep.Problems)
		}
	})

	t.Run("改中间一条并重算其后的链", func(t *testing.T) {
		dir, cps := setup(t)
		rechain(t, dir, 2, editData)
		// 链本身自洽，没有检查点时看不出来。
		mustOK(t, verify(t, dir, nil))
		// 改动点之后上报过的检查点对不上。
		rep := verify(t, dir, &cps[4])
		if rep.OK() || rep.Checkpoint != journal.CheckpointMismatch {
			t.Fatalf("检查点应对不上：%+v", rep)
		}
		// 改动点之前的检查点仍对得上：检查点只担保它之前的部分。
		rep = verify(t, dir, &cps[1])
		if !rep.OK() || rep.Checkpoint != journal.CheckpointMatched {
			t.Fatalf("改动点之前的检查点应对得上：%+v", rep)
		}
	})

	t.Run("删中间一行", func(t *testing.T) {
		dir, _ := setup(t)
		files, lines := readLines(t, dir)
		writeLines(t, files[0], slices.Delete(lines[0], 3, 4))
		rep := verify(t, dir, nil)
		if rep.OK() || !strings.Contains(rep.Problems[0].Reason, "chain break") {
			t.Fatalf("应报链断开：%+v", rep.Problems)
		}
	})

	t.Run("删掉末尾回滚", func(t *testing.T) {
		dir, cps := setup(t)
		files, lines := readLines(t, dir)
		writeLines(t, files[0], lines[0][:4])
		mustOK(t, verify(t, dir, nil))
		rep := verify(t, dir, &cps[5])
		if rep.OK() || rep.Checkpoint != journal.CheckpointBeyondEnd {
			t.Fatalf("应报日志比检查点短：%+v", rep)
		}
	})

	t.Run("删掉开头而没有截断说明", func(t *testing.T) {
		dir, cps := setup(t)
		files, lines := readLines(t, dir)
		writeLines(t, files[0], lines[0][2:])
		rep := verify(t, dir, nil)
		if rep.OK() || !strings.Contains(rep.Problems[0].Reason, "no truncation record") {
			t.Fatalf("应报链头缺失：%+v", rep.Problems)
		}
		rep = verify(t, dir, &cps[0])
		if rep.Checkpoint != journal.CheckpointMissing {
			t.Fatalf("早于链头的检查点没有截断说明时应报 Missing：%+v", rep)
		}
	})

	t.Run("非规范写法", func(t *testing.T) {
		dir, _ := setup(t)
		files, lines := readLines(t, dir)
		lines[0][1] = bytes.Replace(lines[0][1], []byte(`"seq":2,`), []byte(`"seq": 2,`), 1)
		writeLines(t, files[0], lines[0])
		rep := verify(t, dir, nil)
		if rep.OK() || !strings.Contains(rep.Problems[0].Reason, "canonical") {
			t.Fatalf("应报非规范写法：%+v", rep.Problems)
		}
	})

	t.Run("错误的检查点", func(t *testing.T) {
		dir, cps := setup(t)
		bad := journal.Checkpoint{Seq: cps[2].Seq, Hash: cps[3].Hash}
		if rep := verify(t, dir, &bad); rep.Checkpoint != journal.CheckpointMismatch {
			t.Fatalf("应报 Mismatch：%+v", rep)
		}
		genesis := journal.Checkpoint{Seq: 0, Hash: journal.GenesisHash}
		if rep := verify(t, dir, &genesis); !rep.OK() || rep.Checkpoint != journal.CheckpointMatched {
			t.Fatalf("创世检查点应对得上：%+v", rep)
		}
	})
}

// fill 追加 n 条约 6 KB 的记录，返回每次追加之后的链头（含大小上限写下的 truncated 记录），按序号索引。
func fill(t *testing.T, j *journal.Journal, n int, heads map[int64]journal.Checkpoint) []journal.Checkpoint {
	t.Helper()
	big := journal.Admin{Command: "fill", Detail: map[string]string{"pad": strings.Repeat("p", 6000)}}
	var cps []journal.Checkpoint
	for range n {
		cp, err := j.Append(journal.EventAdmin, big)
		if err != nil {
			t.Fatal(err)
		}
		cps = append(cps, cp)
		heads[cp.Seq] = cp
		if h, err := j.Head(); err == nil {
			heads[h.Seq] = h
		}
	}
	return cps
}

// TestRotationAndSizeCap：到单文件上限换文件；总量超过上限时先写 truncated、再删最旧的文件；
// Verify 用截断说明解释链头的缺失。
func TestRotationAndSizeCap(t *testing.T) {
	dir := t.TempDir()
	o := journal.Options{MaxFileBytes: 2 * journal.MaxRecordBytes, MaxTotalBytes: 4 * journal.MaxRecordBytes}
	j := open(t, dir, o)
	all := map[int64]journal.Checkpoint{}
	cps := fill(t, j, 40, all)
	files, _ := readLines(t, dir)
	var total int64
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			t.Fatal(err)
		}
		if st.Size() > o.MaxFileBytes {
			t.Fatalf("%s 有 %d 字节，超过单文件上限", f, st.Size())
		}
		total += st.Size()
	}
	if total > o.MaxTotalBytes {
		t.Fatalf("总量 %d 超过上限 %d", total, o.MaxTotalBytes)
	}
	if filepath.Base(files[0]) == "000001.log" {
		t.Fatal("最旧的文件应已被删掉")
	}
	rep := verifyWith(t, dir, &cps[0], o)
	mustOK(t, rep)
	if rep.Checkpoint != journal.CheckpointTruncated {
		t.Fatalf("早于现存链头的检查点应判为 Truncated：%+v", rep.Checkpoint)
	}
	if len(rep.Truncations) == 0 || rep.Truncations[0].Reason != journal.TruncSizeCap {
		t.Fatalf("应有大小上限的截断记录：%+v", rep.Truncations)
	}
	head, _ := j.Head()
	if rep.Last != head {
		t.Fatalf("Verify 的最后一条 %+v，链头 %+v", rep.Last, head)
	}
	mustOK(t, verifyWith(t, dir, &head, o))

	// 检查点正好是被截掉的最后一条：与现存第一条记录的 prev 比对，不只是 Truncated。
	last, ok := all[rep.First.Seq-1]
	if !ok {
		t.Fatalf("没有记下序号 %d 的检查点", rep.First.Seq-1)
	}
	if r := verifyWith(t, dir, &last, o); !r.OK() || r.Checkpoint != journal.CheckpointMatched {
		t.Fatalf("截掉的最后一条应判为 Matched：%+v", r)
	}
	bad := journal.Checkpoint{Seq: last.Seq, Hash: head.Hash}
	if r := verifyWith(t, dir, &bad, o); r.OK() || r.Checkpoint != journal.CheckpointMismatch {
		t.Fatalf("截掉的最后一条哈希不同应判为 Mismatch：%+v", r)
	}

	// 再删掉现存最旧的文件：这一段没有截断说明。
	if err := os.Remove(files[0]); err != nil {
		t.Fatal(err)
	}
	if rep := verifyWith(t, dir, nil, o); rep.OK() {
		t.Fatal("没有截断说明的缺失应被发现")
	}
}

// forgeSizeCapNote 模拟本机 root：在最后一个文件末尾补一条照样接得上链、写法规范的 size-cap 说明，
// 声称丢到 through（序号与哈希）为止。返回它的检查点。
func forgeSizeCapNote(t *testing.T, dir string, through journal.Checkpoint, dropped []string) journal.Checkpoint {
	t.Helper()
	files, lines := readLines(t, dir)
	tail := lines[len(lines)-1]
	lastLine := tail[len(tail)-1]
	var head struct {
		Seq  int64     `json:"seq"`
		Time time.Time `json:"time"`
	}
	if err := json.Unmarshal(lastLine, &head); err != nil {
		t.Fatal(err)
	}
	_, headHash := refHash(t, lastLine)
	data, err := json.Marshal(journal.Truncation{Reason: journal.TruncSizeCap, Files: dropped,
		DroppedThroughSeq: through.Seq, DroppedThroughHash: through.Hash})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := json.Marshal(journal.Record{Seq: head.Seq + 1, Time: head.Time.Add(time.Second), Prev: headHash,
		Event: journal.EventTruncated, Data: data})
	if err != nil {
		t.Fatal(err)
	}
	writeLines(t, files[len(files)-1], append(tail, ln))
	_, h := refHash(t, ln)
	return journal.Checkpoint{Seq: head.Seq + 1, Hash: h}
}

// firstRecordPrev 返回 path 第一行记录的序号与 prev：伪造者照着它写“丢到的最后一条”。
func firstRecordPrev(t *testing.T, path string) journal.Checkpoint {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var r struct {
		Seq  int64  `json:"seq"`
		Prev string `json:"prev"`
	}
	if err := json.Unmarshal(bytes.SplitN(b, []byte("\n"), 2)[0], &r); err != nil {
		t.Fatal(err)
	}
	return journal.Checkpoint{Seq: r.Seq - 1, Hash: r.Prev}
}

// TestForgedSizeCapNote：本机 root 删掉最旧的文件，再在末尾补一条照样接得上链的 size-cap 说明。
// 留下的记录远少于大小上限会留下的量，说明不可信：链头的缺失按删改报告，早于链头的检查点是
// Missing 而不是 Truncated，最新的检查点虽然对得上，报告也不是 OK。
func TestForgedSizeCapNote(t *testing.T) {
	o := journal.Options{MaxFileBytes: 2 * journal.MaxRecordBytes, MaxTotalBytes: 8 * journal.MaxRecordBytes}
	// 700 条记录写满三个文件，总量不到上限（没有真的截断）。只写一次，每个子测试拿一份副本。
	template := t.TempDir()
	cps := appendN(t, open(t, template, o), 700)
	if files, _ := readLines(t, template); len(files) < 3 {
		t.Fatalf("应写满至少三个文件，只有 %d 个", len(files))
	}
	mustOK(t, verifyWith(t, template, &cps[len(cps)-1], o))
	setup := func(t *testing.T) (string, []journal.Checkpoint) {
		dir := t.TempDir()
		names, err := filepath.Glob(filepath.Join(template, "*.log"))
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range names {
			b, err := os.ReadFile(n)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, filepath.Base(n)), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return dir, cps
	}
	// expectCaught 核对伪造被发现、原因里有 reason。damaged 为假时另核对伪造的记录本身规范、接得上链
	// （否则测的不是可信与否这条规则）。
	expectCaught := func(t *testing.T, dir string, cps []journal.Checkpoint, forged journal.Checkpoint, reason string, damaged bool) {
		t.Helper()
		for _, cp := range []journal.Checkpoint{cps[10], cps[len(cps)-1], forged} {
			rep := verifyWith(t, dir, &cp, o)
			if rep.OK() {
				t.Fatalf("检查点 %d：伪造的截断说明不应让日志判为可信：%+v", cp.Seq, rep)
			}
			if !slices.ContainsFunc(rep.Problems, func(p journal.Problem) bool { return strings.Contains(p.Reason, reason) }) {
				t.Fatalf("检查点 %d：问题里应有 %q：%+v", cp.Seq, reason, rep.Problems)
			}
			for _, p := range rep.Problems {
				if !damaged && (strings.Contains(p.Reason, "unreadable") || strings.Contains(p.Reason, "chain break")) {
					t.Fatalf("伪造的记录本身应是规范、接得上链的：%+v", p)
				}
			}
			if cp.Seq == cps[10].Seq && rep.Checkpoint != journal.CheckpointMissing {
				t.Fatalf("早于链头的检查点应判为 Missing：%v", rep.Checkpoint)
			}
		}
	}

	t.Run("删掉最旧的文件、末尾补一条说明", func(t *testing.T) {
		dir, cps := setup(t)
		first := filepath.Join(dir, "000001.log")
		through := firstRecordPrev(t, filepath.Join(dir, "000002.log"))
		if err := os.Remove(first); err != nil {
			t.Fatal(err)
		}
		forged := forgeSizeCapNote(t, dir, through, []string{"000001.log"})
		expectCaught(t, dir, cps, forged, "retained bytes", false)
	})

	t.Run("说明里的哈希对不上", func(t *testing.T) {
		dir, cps := setup(t)
		through := firstRecordPrev(t, filepath.Join(dir, "000002.log"))
		through.Hash = cps[0].Hash
		if err := os.Remove(filepath.Join(dir, "000001.log")); err != nil {
			t.Fatal(err)
		}
		forged := forgeSizeCapNote(t, dir, through, []string{"000001.log"})
		expectCaught(t, dir, cps, forged, "names hash", false)
	})

	t.Run("链头不在文件开头", func(t *testing.T) {
		// 删掉最旧的文件，再把下一个文件的第一行改坏：现存的链从那个文件的第二行开始，不是大小上限
		// 删得出的样子（它只删整个文件）。
		dir, cps := setup(t)
		files, lines := readLines(t, dir)
		if err := os.Remove(files[0]); err != nil {
			t.Fatal(err)
		}
		lines[1][0] = []byte("garbage")
		writeLines(t, files[1], lines[1])
		var second struct {
			Seq  int64  `json:"seq"`
			Prev string `json:"prev"`
		}
		if err := json.Unmarshal(lines[1][1], &second); err != nil {
			t.Fatal(err)
		}
		forged := forgeSizeCapNote(t, dir, journal.Checkpoint{Seq: second.Seq - 1, Hash: second.Prev}, []string{"000001.log"})
		expectCaught(t, dir, cps, forged, "only drops whole files", true)
	})

	t.Run("从文件中间删起并重写文件", func(t *testing.T) {
		// 改写成链头正好在文件开头也不行：留下的字节数仍远少于大小上限会留下的。
		dir, cps := setup(t)
		files, lines := readLines(t, dir)
		if err := os.Remove(files[0]); err != nil {
			t.Fatal(err)
		}
		writeLines(t, files[1], lines[1][3:])
		forged := forgeSizeCapNote(t, dir, firstRecordPrev(t, files[1]), []string{"000001.log"})
		expectCaught(t, dir, cps, forged, "retained bytes", false)
	})
}

// TestSizeCapPartialDeletion：大小上限写下说明之后、删文件删到一半崩溃。说明丢到的序号大于实际
// 缺失的，那一段还在、哈希对得上，仍是可信的截断。
func TestSizeCapPartialDeletion(t *testing.T) {
	dir := t.TempDir()
	wide := journal.Options{MaxFileBytes: 2 * journal.MaxRecordBytes, MaxTotalBytes: 16 * journal.MaxRecordBytes}
	all := map[int64]journal.Checkpoint{}
	fill(t, open(t, dir, wide), 60, all)
	files, _ := readLines(t, dir)
	if len(files) < 6 {
		t.Fatalf("应写满至少六个文件，只有 %d 个", len(files))
	}
	saved := map[string][]byte{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		saved[f] = b
	}

	// 换成更小的总量上限再写一条：一次删掉好几个文件。
	narrow := journal.Options{MaxFileBytes: wide.MaxFileBytes, MaxTotalBytes: 6 * journal.MaxRecordBytes}
	cps := fill(t, open(t, dir, narrow), 1, all)
	rep := verifyWith(t, dir, &cps[0], narrow)
	mustOK(t, rep)
	var dropped []string
	for _, f := range files {
		if _, err := os.Stat(f); errors.Is(err, os.ErrNotExist) {
			dropped = append(dropped, f)
		}
	}
	if len(dropped) < 2 || len(rep.Truncations) != 1 || len(rep.Truncations[0].Files) != len(dropped) {
		t.Fatalf("应一次删掉至少两个文件并写一条说明：删了 %v，说明 %+v", dropped, rep.Truncations)
	}

	// 崩溃在删最后一个文件之前：把它放回去。
	lastDropped := dropped[len(dropped)-1]
	if err := os.WriteFile(lastDropped, saved[lastDropped], 0o600); err != nil {
		t.Fatal(err)
	}
	rep = verifyWith(t, dir, &cps[0], narrow)
	mustOK(t, rep)
	if note := rep.Truncations[0]; rep.First.Seq-1 >= note.DroppedThroughSeq {
		t.Fatalf("说明丢到 %d，现存第一条 %d：应是删到一半", note.DroppedThroughSeq, rep.First.Seq)
	}
	// 放回去的那一段里的检查点照常比对，早于它的是 Truncated。
	inside := all[rep.First.Seq]
	if r := verifyWith(t, dir, &inside, narrow); !r.OK() || r.Checkpoint != journal.CheckpointMatched {
		t.Fatalf("还在的记录应判为 Matched：%+v", r)
	}
	before := all[rep.First.Seq-2]
	if r := verifyWith(t, dir, &before, narrow); !r.OK() || r.Checkpoint != journal.CheckpointTruncated {
		t.Fatalf("已删的记录应判为 Truncated：%+v", r)
	}
}

// TestTornTail：写到一半崩溃留下半行。Verify 只标记；下次打开截掉半行、记一条 torn-tail，链照常。
func TestTornTail(t *testing.T) {
	dir := t.TempDir()
	j := open(t, dir, journal.Options{})
	appendN(t, j, 3)
	path := filepath.Join(dir, "000001.log")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	half := `{"seq":4,"time":"2026-12-12T08:00:09Z","prev":"sha256:`
	if _, err := f.WriteString(half); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	rep := verify(t, dir, nil)
	if !rep.OK() || !rep.TornTail {
		t.Fatalf("半行只标记、不算问题：%+v", rep)
	}

	j2 := open(t, dir, journal.Options{})
	h, err := j2.Head()
	if err != nil || h.Seq != 4 {
		t.Fatalf("修复后链头应是 torn-tail 记录（第 4 条）：%+v, %v", h, err)
	}
	cp, err := j2.Append(journal.EventAdmin, nil)
	if err != nil {
		t.Fatal(err)
	}
	rep = verify(t, dir, &cp)
	mustOK(t, rep)
	if rep.TornTail || len(rep.Truncations) != 1 || rep.Truncations[0].Reason != journal.TruncTornTail ||
		rep.Truncations[0].DroppedBytes != int64(len(half)) {
		t.Fatalf("应有一条 torn-tail 记录：%+v", rep)
	}
	// 第一个 Journal 的缓存过时了（文件被另一个写入者改过），它也要接在盘上的链头之后。
	cp2, err := j.Append(journal.EventAdmin, nil)
	if err != nil || cp2.Seq != cp.Seq+1 {
		t.Fatalf("另一个写入者应接着写：%+v, %v", cp2, err)
	}
	mustOK(t, verify(t, dir, &cp2))
}

// TestDamagedTail：最后一行完整但读不出。原文件留作证据，从最后一条可读的记录接着写到新文件。
func TestDamagedTail(t *testing.T) {
	dir := t.TempDir()
	j := open(t, dir, journal.Options{})
	cps := appendN(t, j, 3)
	path := filepath.Join(dir, "000001.log")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("garbage that is not a record\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	before, _ := os.ReadFile(path)

	j2 := open(t, dir, journal.Options{})
	cp, err := j2.Append(journal.EventAdmin, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cp.Seq != cps[2].Seq+2 {
		t.Fatalf("应接在最后一条可读的记录之后（damaged-tail 一条、新记录一条）：%+v", cp)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("损坏的文件应原样保留")
	}
	if _, err := os.Stat(filepath.Join(dir, "000002.log")); err != nil {
		t.Fatalf("应换到新文件：%v", err)
	}
	rep := verify(t, dir, &cp)
	if len(rep.Problems) != 1 || rep.Problems[0].Line != 4 || !strings.Contains(rep.Problems[0].Reason, "unreadable") {
		t.Fatalf("只应报那一行读不出，链照常：%+v", rep.Problems)
	}
	if rep.Checkpoint != journal.CheckpointMatched || len(rep.Truncations) != 1 || rep.Truncations[0].Reason != journal.TruncDamagedTail {
		t.Fatalf("报告 %+v", rep)
	}
}

// TestEmptyNewestSegment：换文件时刚建好空文件就崩溃。重新打开后链头取自上一个文件，接着写进空文件。
func TestEmptyNewestSegment(t *testing.T) {
	dir := t.TempDir()
	j := open(t, dir, journal.Options{})
	cps := appendN(t, j, 2)
	if err := os.WriteFile(filepath.Join(dir, "000002.log"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	j2 := open(t, dir, journal.Options{})
	cp, err := j2.Append(journal.EventAdmin, nil)
	if err != nil || cp.Seq != cps[1].Seq+1 {
		t.Fatalf("%+v, %v", cp, err)
	}
	mustOK(t, verify(t, dir, &cp))
	if st, _ := os.Stat(filepath.Join(dir, "000002.log")); st.Size() == 0 {
		t.Fatal("应写进空的新文件")
	}
}

// TestConcurrentWriters：两个进程（这里是两个 Journal）同时追加，链不分叉、序号连续。
func TestConcurrentWriters(t *testing.T) {
	dir := t.TempDir()
	a := open(t, dir, journal.Options{})
	b := open(t, dir, journal.Options{})
	const each = 30
	var wg sync.WaitGroup
	for _, j := range []*journal.Journal{a, b, a} {
		wg.Go(func() {
			for range each {
				if _, err := j.Append(journal.EventAdmin, journal.Admin{Command: "x"}); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
	head, err := b.Head()
	if err != nil {
		t.Fatal(err)
	}
	rep := verify(t, dir, &head)
	mustOK(t, rep)
	if rep.Records != 3*each || head.Seq != 3*each {
		t.Fatalf("记录 %d、链头 %d，应为 %d", rep.Records, head.Seq, 3*each)
	}
}

func TestOpenChecks(t *testing.T) {
	loose := filepath.Join(t.TempDir(), "j")
	if err := os.Mkdir(loose, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(loose, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := journal.Open(loose, journal.Options{}); err == nil {
		t.Fatal("其他用户可写的目录应被拒绝")
	}
	if _, err := journal.Open(t.TempDir(), journal.Options{MaxFileBytes: 1 << 20, MaxTotalBytes: 1 << 20}); err == nil {
		t.Fatal("总量上限小于两个文件应被拒绝")
	}
	if _, err := journal.Open(t.TempDir(), journal.Options{MaxFileBytes: 1024}); err == nil {
		t.Fatal("单文件上限容不下两条最大的记录应被拒绝")
	}
	if _, err := journal.Verify(t.TempDir(), nil, journal.VerifyOptions{MaxFileBytes: 1 << 20, MaxTotalBytes: 1 << 20}); err == nil {
		t.Fatal("Verify 与 Open 用同一套上限规则")
	}
}

// fuzzSeeds 给两个模糊测试相同的种子：一份正常的日志、半行、尾随垃圾、空行、单条记录。
func fuzzSeeds(f *testing.F) {
	seedDir := f.TempDir()
	j, err := journal.Open(seedDir, journal.Options{Now: clock()})
	if err != nil {
		f.Fatal(err)
	}
	for range 3 {
		if _, err := j.Append(journal.EventAdmin, journal.Admin{Command: "seed"}); err != nil {
			f.Fatal(err)
		}
	}
	good, err := os.ReadFile(filepath.Join(seedDir, "000001.log"))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(good)
	f.Add(good[:len(good)-7])
	f.Add(append(append([]byte{}, good...), "x\n"...))
	f.Add([]byte("\n\n\n"))
	f.Add([]byte(`{"seq":1,"time":"2026-12-12T08:00:01Z","prev":"` + journal.GenesisHash + `","event":"admin","data":{}}` + "\n"))
}

// FuzzVerify：任意内容的日志文件都不让 Verify panic，也不让它返回 error（error 只留给 I/O）。
func FuzzVerify(f *testing.F) {
	fuzzSeeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "000001.log"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		rep, err := journal.Verify(dir, &journal.Checkpoint{Seq: 2, Hash: journal.GenesisHash}, journal.VerifyOptions{})
		if err != nil {
			t.Fatalf("Verify 只在 I/O 出错时返回 error：%v", err)
		}
		if rep.Records > 0 && rep.Last.Seq < rep.First.Seq {
			t.Fatalf("最后一条早于第一条：%+v", rep)
		}
	})
}

// FuzzRecover：任意内容的日志文件都不让 Open 与 Append 失败或 panic；追加之后 Verify 的最后一条
// 就是链头，且链在新记录处接得上（修复只截掉半行、不改别的行）。每次都 fsync，比 FuzzVerify 慢。
func FuzzRecover(f *testing.F) {
	fuzzSeeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "000001.log"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		j, err := journal.Open(dir, journal.Options{Now: clock()})
		if err != nil {
			t.Fatalf("Open 不应因内容失败：%v", err)
		}
		cp, err := j.Append(journal.EventAdmin, nil)
		if err != nil {
			t.Fatal(err)
		}
		rep, err := journal.Verify(dir, &cp, journal.VerifyOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Last != cp || rep.Checkpoint != journal.CheckpointMatched || rep.TornTail {
			t.Fatalf("追加之后 %+v，链头 %+v", rep, cp)
		}
		for _, p := range rep.Problems {
			if p.Seq == cp.Seq {
				t.Fatalf("新记录处的链不应断开：%+v", p)
			}
		}
	})
}
