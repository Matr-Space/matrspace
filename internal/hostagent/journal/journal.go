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

package journal

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"matrspace.com/matrspace/internal/hostagent/state/atomicfile"
)

// 默认大小（实现规格 lifecycle §9.2.3）。
const (
	DefaultMaxFileBytes  = 16 << 20
	DefaultMaxTotalBytes = 256 << 20
)

// DirName 是审计目录在 agent 数据目录里的名字。
const DirName = "journal"

const (
	fileMode = 0o600
	dirMode  = 0o700
	// lockBase 加上 atomicfile.LockSuffix 是锁文件名（journal.lock）。
	lockBase = "journal"
)

// 截断记录的原因。
const (
	// TruncSizeCap：总量超过上限，丢掉了最旧的文件。
	TruncSizeCap = "size-cap"
	// TruncTornTail：最后一行没写完（写入时崩溃），截掉了那半行。
	TruncTornTail = "torn-tail"
	// TruncDamagedTail：最后一行完整但读不出（被改或损坏）；原文件保留，从最后一条可读的记录接着写到新文件。
	TruncDamagedTail = "damaged-tail"
)

// Truncation 是 truncated 记录的 data。
type Truncation struct {
	Reason string `json:"reason"`
	// File 是修复的文件（torn-tail、damaged-tail）。
	File string `json:"file,omitempty"`
	// Files 是丢掉的文件（size-cap）。
	Files []string `json:"files,omitempty"`
	// DroppedBytes 是截掉的半行的字节数（torn-tail）。
	DroppedBytes int64 `json:"droppedBytes,omitempty"`
	// DroppedThroughSeq 与 DroppedThroughHash 是丢掉的最后一条记录（size-cap）：留下的第一条记录的
	// prev 就是这个哈希，Verify 据此解释链头的缺失。
	DroppedThroughSeq  int64  `json:"droppedThroughSeq,omitempty"`
	DroppedThroughHash string `json:"droppedThroughHash,omitempty"`
}

// Options 是 Open 的参数；零值取默认。
type Options struct {
	// MaxFileBytes 是单个文件的上限，到了就换下一个文件。默认 16 MiB。
	MaxFileBytes int64
	// MaxTotalBytes 是全部文件的上限，超过时丢掉最旧的文件。默认 256 MiB，至少是 MaxFileBytes 的两倍。
	// 两个上限要与校验时（VerifyOptions）相同；生产上都取默认。
	MaxTotalBytes int64
	// Now 给记录的时间；默认 time.Now。
	Now func() time.Time
	// Mirror 收到每条落盘后的记录（journald），可为 nil。
	Mirror Mirror
}

// limits 给大小上限取默认值并核对：单个文件至少容得下两条最大的记录，总量至少是两个文件。写入
// （Open）与校验（Verify）用同一套规则，Verify 判断截断说明是否可信时依赖这两个值。
func limits(maxFile, maxTotal int64) (int64, int64, error) {
	if maxFile == 0 {
		maxFile = DefaultMaxFileBytes
	}
	if maxTotal == 0 {
		maxTotal = DefaultMaxTotalBytes
	}
	if maxFile < 2*MaxRecordBytes || maxTotal < 2*maxFile {
		return 0, 0, fmt.Errorf("journal: need MaxFileBytes >= %d and MaxTotalBytes >= 2*MaxFileBytes, got %d and %d",
			2*MaxRecordBytes, maxFile, maxTotal)
	}
	return maxFile, maxTotal, nil
}

// Mirror 收到每条已落盘的记录。它的失败不影响本地审计。
type Mirror interface {
	Mirror(r *Record, line []byte, hash string)
}

var (
	// ErrReservedEvent 表示调用方要写只有本包能写的事件（truncated）。
	ErrReservedEvent = errors.New("journal: event is reserved")
	// ErrUnknownEvent 表示事件不在 Events 里。
	ErrUnknownEvent = errors.New("journal: unknown event")
	// ErrRecordTooLarge 表示一条记录超过 MaxRecordBytes。
	ErrRecordTooLarge = errors.New("journal: record too large")
	// ErrClosed 表示 Journal 已关闭。
	ErrClosed = errors.New("journal: closed")
)

// Journal 是一个审计目录的写入者。并发安全；同一目录可以有多个 Journal（多个进程），追加由
// journal.lock 互斥。
type Journal struct {
	dir  string
	opts Options

	mu     sync.Mutex
	closed bool
	// cached 为 true 时，cur 与 head 对应盘上的当前状态（cur 的大小与盘上相同即认为没被别人改过）。
	cached bool
	cur    *segment
	head   Checkpoint
	// pending 是已落盘、还没交给 Mirror 的记录。
	pending []mirrored
}

type mirrored struct {
	rec  *Record
	line []byte
	hash string
}

// Open 打开（必要时创建，0700）审计目录 dir，修复崩溃留下的半行，取得链头。
func Open(dir string, o Options) (*Journal, error) {
	var err error
	if o.MaxFileBytes, o.MaxTotalBytes, err = limits(o.MaxFileBytes, o.MaxTotalBytes); err != nil {
		return nil, err
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if err := atomicfile.EnsurePrivateDir(dir, dirMode); err != nil {
		return nil, fmt.Errorf("journal: %w", err)
	}
	j := &Journal{dir: dir, opts: o}
	j.mu.Lock()
	defer j.mu.Unlock()
	err = j.locked(func() error { return j.syncLocked() })
	j.flushMirror()
	if err != nil {
		return nil, err
	}
	return j, nil
}

// Dir 返回审计目录。
func (j *Journal) Dir() string { return j.dir }

// Append 追加一条记录并落盘（fsync），返回它的检查点。data 编码为 JSON 对象（nil 为 {}）。
// 返回错误而检查点的 Seq 非零时，记录已落盘，错误来自其后的大小上限处理。
func (j *Journal) Append(ev Event, data any) (Checkpoint, error) {
	if ev == EventTruncated {
		return Checkpoint{}, ErrReservedEvent
	}
	if !slices.Contains(Events, ev) {
		return Checkpoint{}, fmt.Errorf("%w: %q", ErrUnknownEvent, ev)
	}
	payload, err := encodeData(data)
	if err != nil {
		return Checkpoint{}, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return Checkpoint{}, ErrClosed
	}
	var cp Checkpoint
	err = j.locked(func() error {
		if err := j.syncLocked(); err != nil {
			return err
		}
		var err error
		if cp, err = j.writeLocked(ev, payload); err != nil {
			return err
		}
		if err := j.enforceCapLocked(); err != nil {
			return fmt.Errorf("journal: record %d written, enforcing the size cap failed: %w", cp.Seq, err)
		}
		return nil
	})
	j.flushMirror()
	return cp, err
}

// Head 返回最新一条记录的检查点（没有记录时为 {0, GenesisHash}），按盘上的现状（别的进程追加过
// 也算）。
func (j *Journal) Head() (Checkpoint, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return Checkpoint{}, ErrClosed
	}
	err := j.locked(func() error { return j.syncLocked() })
	j.flushMirror()
	return j.head, err
}

// Close 关闭 Journal；之后的 Append 与 Head 返回 ErrClosed。
func (j *Journal) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.closed = true
	return nil
}

// locked 在审计目录的 flock 排他锁下运行 fn。
func (j *Journal) locked(fn func() error) error {
	unlock, err := atomicfile.Lock(filepath.Join(j.dir, lockBase), true)
	if err != nil {
		return fmt.Errorf("journal: %w", err)
	}
	defer unlock()
	return fn()
}

func (j *Journal) flushMirror() {
	pending := j.pending
	j.pending = nil
	if j.opts.Mirror == nil {
		return
	}
	for _, m := range pending {
		j.opts.Mirror.Mirror(m.rec, m.line, m.hash)
	}
}

// syncLocked 让 cur 与 head 对上盘上的现状：当前文件没变（编号与大小相同）时直接用缓存，否则重新
// 从尾部取链头，顺带修复崩溃留下的半行与读不出的最后一行。
func (j *Journal) syncLocked() error {
	segs, err := listSegments(j.dir)
	if err != nil {
		return fmt.Errorf("journal: %w", err)
	}
	if j.cached {
		switch {
		case len(segs) == 0 && j.cur == nil:
			return nil
		case len(segs) > 0 && j.cur != nil && segs[len(segs)-1].index == j.cur.index && segs[len(segs)-1].size == j.cur.size:
			return nil
		}
	}
	j.cached = false
	return j.recoverLocked(segs)
}

func (j *Journal) recoverLocked(segs []segment) error {
	if len(segs) == 0 {
		j.cur, j.head, j.cached = nil, Checkpoint{Seq: 0, Hash: GenesisHash}, true
		return nil
	}
	var notes []Truncation
	newest := segs[len(segs)-1]
	damaged := false
	torn, err := tornTail(newest.path, newest.size)
	switch {
	case errors.Is(err, errLongLine):
		damaged = true
	case err != nil:
		return fmt.Errorf("journal: %w", err)
	case torn > 0:
		if err := truncateFile(newest.path, newest.size-torn); err != nil {
			return fmt.Errorf("journal: repair %s: %w", newest.name, err)
		}
		newest.size -= torn
		segs[len(segs)-1] = newest
		notes = append(notes, Truncation{Reason: TruncTornTail, File: newest.name, DroppedBytes: torn})
	}
	var head Checkpoint
	var damagedSeg string
	if !damaged {
		head, damagedSeg, err = headFromTail(segs)
		if err != nil {
			return fmt.Errorf("journal: %w", err)
		}
		damaged = damagedSeg != ""
	} else {
		damagedSeg = newest.name
	}
	cur := newest
	if damaged {
		// 损坏的文件留作证据，不再往里写；从最后一条可读的记录接着写到新文件。
		if head, err = lastValid(segs); err != nil {
			return fmt.Errorf("journal: %w", err)
		}
		next, err := createSegment(j.dir, newest.index+1)
		if err != nil {
			return fmt.Errorf("journal: %w", err)
		}
		cur = next
		notes = append(notes, Truncation{Reason: TruncDamagedTail, File: damagedSeg})
	}
	j.cur, j.head, j.cached = &cur, head, true
	for _, n := range notes {
		if err := j.writeTruncation(n); err != nil {
			return err
		}
	}
	return nil
}

// headFromTail 从最新的文件往前，取第一个非空文件的最后一行作链头。最后一行读不出时返回那个文件名。
func headFromTail(segs []segment) (Checkpoint, string, error) {
	for i := len(segs) - 1; i >= 0; i-- {
		s := segs[i]
		ln, ok, err := lastLine(s.path, s.size)
		if errors.Is(err, errLongLine) {
			return Checkpoint{}, s.name, nil
		}
		if err != nil {
			return Checkpoint{}, "", err
		}
		if !ok {
			continue
		}
		// 读不出不是 I/O 错误：交给调用方按“最后一行损坏”处理。
		cp, ok := checkpointOf(ln)
		if !ok {
			return Checkpoint{}, s.name, nil
		}
		return cp, "", nil
	}
	return Checkpoint{Seq: 0, Hash: GenesisHash}, "", nil
}

// checkpointOf 解析一行并返回它的检查点；读不出时 ok 为 false。
func checkpointOf(ln []byte) (cp Checkpoint, ok bool) {
	r, h, err := parseWithHash(ln)
	if err != nil {
		return Checkpoint{}, false
	}
	return Checkpoint{Seq: r.Seq, Hash: h}, true
}

// lastValid 从最新的文件往前逐行扫描，返回最后一条读得出的记录；一条也没有时是创世。
func lastValid(segs []segment) (Checkpoint, error) {
	for i := len(segs) - 1; i >= 0; i-- {
		var found *Checkpoint
		err := eachLine(segs[i].path, func(l line) error {
			if l.tooLong || !l.complete {
				return nil
			}
			if cp, ok := checkpointOf(l.data); ok {
				found = &cp
			}
			return nil
		})
		if err != nil {
			return Checkpoint{}, err
		}
		if found != nil {
			return *found, nil
		}
	}
	return Checkpoint{Seq: 0, Hash: GenesisHash}, nil
}

func createSegment(dir string, index int64) (segment, error) {
	s := segment{index: index, name: segmentName(index)}
	s.path = filepath.Join(dir, s.name)
	f, err := atomicfile.OpenFile(s.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if err != nil {
		return segment{}, err
	}
	if err := f.Close(); err != nil {
		return segment{}, err
	}
	return s, atomicfile.SyncDir(dir)
}

func truncateFile(path string, size int64) error {
	f, err := atomicfile.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	if err := f.Truncate(size); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func (j *Journal) writeTruncation(t Truncation) error {
	payload, err := encodeData(t)
	if err != nil {
		return err
	}
	_, err = j.writeLocked(EventTruncated, payload)
	return err
}

// writeLocked 在链头之后写一条记录：需要时先换文件，写入后 fsync。失败时作废缓存，下一次从盘上
// 重新取链头（写到一半的那行由 recoverLocked 截掉并记录）。
func (j *Journal) writeLocked(ev Event, payload json.RawMessage) (Checkpoint, error) {
	rec := &Record{Seq: j.head.Seq + 1, Time: j.opts.Now().UTC(), Prev: j.head.Hash, Event: ev, Data: payload}
	ln, err := encodeLine(rec)
	if err != nil {
		return Checkpoint{}, fmt.Errorf("journal: %w", err)
	}
	ln = append(ln, '\n')
	if len(ln) > MaxRecordBytes {
		return Checkpoint{}, fmt.Errorf("%w: %d bytes, limit %d", ErrRecordTooLarge, len(ln), MaxRecordBytes)
	}
	hash, err := recordHash(rec)
	if err != nil {
		return Checkpoint{}, err
	}
	if j.cur == nil || (j.cur.size > 0 && j.cur.size+int64(len(ln)) > j.opts.MaxFileBytes) {
		next := int64(1)
		if j.cur != nil {
			next = j.cur.index + 1
		}
		s, err := createSegment(j.dir, next)
		if err != nil {
			j.cached = false
			return Checkpoint{}, fmt.Errorf("journal: %w", err)
		}
		j.cur = &s
	}
	f, err := atomicfile.OpenFile(j.cur.path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		j.cached = false
		return Checkpoint{}, fmt.Errorf("journal: %w", err)
	}
	n, werr := f.Write(ln)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		j.cached = false
		return Checkpoint{}, fmt.Errorf("journal: append to %s: %w", j.cur.name, err)
	}
	j.cur.size += int64(n)
	j.head = Checkpoint{Seq: rec.Seq, Hash: hash}
	j.pending = append(j.pending, mirrored{rec: rec, line: ln[:len(ln)-1], hash: hash})
	return j.head, nil
}

// enforceCapLocked 在总量超过上限时，先写一条 truncated 说明要丢到哪条记录，再从最旧的文件删起，
// 直到总量（连同一条记录的余量）在上限之内。当前文件不删。先写说明后删除：删到一半崩溃时，
// 说明已在，Verify 仍能解释链头的缺失（说明里丢到的序号不小于实际缺失的，丢到的那条之后的记录
// 还在、哈希对得上）。
//
// Verify 靠这里的删法判断一条说明是不是大小上限写得出的（sizeCapFloor）：每个文件不超过
// MaxFileBytes，最后删掉的那个文件删之前总量大于 MaxTotalBytes − MaxRecordBytes，所以说明写下时
// 留下的字节数大于 MaxTotalBytes − MaxFileBytes − MaxRecordBytes；删到只剩当前文件仍超过时更多。
// 改这里的删法要同时改 sizeCapFloor。
func (j *Journal) enforceCapLocked() error {
	segs, err := listSegments(j.dir)
	if err != nil {
		return err
	}
	var total int64
	for _, s := range segs {
		total += s.size
	}
	if total <= j.opts.MaxTotalBytes {
		return nil
	}
	limit := j.opts.MaxTotalBytes - MaxRecordBytes
	var drop []segment
	for i := 0; i < len(segs)-1 && total > limit; i++ {
		drop = append(drop, segs[i])
		total -= segs[i].size
	}
	if len(drop) == 0 {
		return nil
	}
	note := Truncation{Reason: TruncSizeCap}
	for _, s := range drop {
		note.Files = append(note.Files, s.name)
	}
	retained := segs[len(drop)]
	if ln, ok, err := firstLine(retained.path); err == nil && ok {
		if r, perr := parseRecord(ln); perr == nil {
			note.DroppedThroughSeq, note.DroppedThroughHash = r.Seq-1, r.Prev
		}
	} else if err == nil && !ok && j.cur != nil && retained.index == j.cur.index {
		// 留下的只有空的当前文件：到目前为止的记录都在要丢的文件里。
		note.DroppedThroughSeq, note.DroppedThroughHash = j.head.Seq, j.head.Hash
	}
	if err := j.writeTruncation(note); err != nil {
		return err
	}
	var errs []error
	for _, s := range drop {
		if err := os.Remove(s.path); err != nil {
			errs = append(errs, err)
		}
	}
	if err := atomicfile.SyncDir(j.dir); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
