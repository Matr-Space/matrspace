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
	"bytes"
	"encoding/json"
	"fmt"
)

// CheckpointResult 是 Verify 对照检查点的结论。
type CheckpointResult string

const (
	// CheckpointNone：没有给检查点。
	CheckpointNone CheckpointResult = ""
	// CheckpointMatched：检查点那条记录在，哈希相同；或检查点正好是被截掉的最后一条，现存第一条
	// 记录的 prev 与它的哈希相同。
	CheckpointMatched CheckpointResult = "Matched"
	// CheckpointTruncated：检查点早于现存的第一条记录，且有可信的截断说明表明那一段是按大小上限
	// 丢掉的。无法比对，但不算删改。
	CheckpointTruncated CheckpointResult = "Truncated"
	// CheckpointMismatch：检查点那条记录在，哈希不同：之前的记录被改过（整条链可能已重算）。
	CheckpointMismatch CheckpointResult = "Mismatch"
	// CheckpointMissing：检查点那条记录应当在却读不出，或检查点早于第一条记录而没有可信的截断说明。
	CheckpointMissing CheckpointResult = "Missing"
	// CheckpointBeyondEnd：日志比检查点短：检查点之后（含）的记录被删掉了。
	CheckpointBeyondEnd CheckpointResult = "BeyondEnd"
)

// Problem 是 Verify 发现的一处问题。
type Problem struct {
	// File 与 Line 定位问题所在（Line 从 1 起；与整份日志相关的问题为空）。
	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`
	// Seq 是相关记录的序号（读不出的行为 0）。
	Seq    int64  `json:"seq,omitempty"`
	Reason string `json:"reason"`
}

// TruncationRecord 是日志里的一条 truncated 记录。
type TruncationRecord struct {
	Seq int64 `json:"seq"`
	Truncation
}

// Report 是 Verify 的结果。
type Report struct {
	// Segments 是日志文件数，Records 是读得出的记录数。
	Segments int   `json:"segments"`
	Records  int64 `json:"records"`
	// First 与 Last 是现存的第一条与最后一条记录。
	First Checkpoint `json:"first"`
	Last  Checkpoint `json:"last"`
	// Truncations 是现存的 truncated 记录（不论可信与否）。
	Truncations []TruncationRecord `json:"truncations,omitempty"`
	// TornTail 表示最后一个文件以半行结束（写入时崩溃，agent 下次打开时修复），不算删改。
	TornTail bool `json:"tornTail,omitempty"`
	// Checkpoint 是对照检查点的结论。
	Checkpoint CheckpointResult `json:"checkpoint,omitempty"`
	// Problems 是发现的问题；为空且检查点不是 Mismatch、Missing、BeyondEnd 时日志可信到检查点为止。
	Problems []Problem `json:"problems,omitempty"`
}

// OK 表示没有发现问题。
func (r *Report) OK() bool { return len(r.Problems) == 0 }

// VerifyOptions 是 Verify 的参数；零值取默认。两个上限要与写入时 Open 的 Options 相同（生产上都取
// 默认）：Verify 据此判断一条 size-cap 截断说明是不是大小上限写得出的。
type VerifyOptions struct {
	MaxFileBytes  int64
	MaxTotalBytes int64
}

// sizeCapFloor 返回大小上限写下截断说明时，留下的字节数（从留下的第一条记录到这条说明之前）的
// 下限（不含）：enforceCapLocked 只删整个文件、不删当前文件，删到总量不超过
// MaxTotalBytes − MaxRecordBytes 为止，而每个文件不超过 MaxFileBytes。
//
// 前提是每个文件都由本包按同样的上限写出。文件被别人追加过（之后按 damaged-tail 换了文件）、或写入
// 时用了更大的上限，删掉它的那次截断可能留不下这么多，Verify 会把它报告为不可信；这两种情形本身
// 已经不正常，报告出来是对的。
func sizeCapFloor(maxFile, maxTotal int64) int64 {
	return maxTotal - maxFile - MaxRecordBytes
}

// fileHead 是一个文件第一行的记录：大小上限只删整个文件，留下的第一条记录必定是某个文件的第一行。
type fileHead struct {
	prev string
	off  int64 // 在整份日志（按文件编号首尾相接）里的起点
}

// sizeCapNote 是一条 size-cap 截断记录与它在整份日志里的起点。
type sizeCapNote struct {
	seq int64
	t   Truncation
	off int64
}

// Verify 重算 dir 里整条链并与检查点 cp（可为 nil）比对（实现规格 lifecycle §9.2.3
// journal.Verify(dir, checkpoint)）。只读，不取锁；只在参数不对、读目录或文件出错时返回 error，链上的
// 问题都在 Report.Problems 里。
//
// 能发现的：读不出或非规范的行；序号或 prev 接不上（中间被改、被删、被插入）；链头缺失而没有可信的
// 截断说明；与检查点对不上。本机 root 从改动点往后重算整条链时，链本身是自洽的，只有检查点能发现。
//
// 链头缺失（第一条记录的序号大于 1）只由一条可信的 size-cap 说明解释。可信指它可能由大小上限写出：
//
//   - 现存的第一条记录是某个文件的第一行（大小上限只删整个文件）；
//   - 说明丢到的序号不小于缺失的最后一条；丢到的那条之后的记录是某个文件的第一行，它的 prev 就是
//     说明里的哈希（正好相等时就是现存的第一条；更大时是删到一半崩溃，那一段还在、链对得上）；
//   - 从那条记录到这条说明之前的字节数大于 sizeCapFloor：真的截断时留下的至少这么多。
//
// 第三条挡的是删掉最旧的文件、再在末尾补一条照样接得上链的伪造说明：伪造者要先补足同样多的记录，
// 这与反复追加记录、让大小上限把旧文件挤掉是同一回事。这种冲掉审计的做法本地分辨不出，要靠 hub
// 对照检查点的序号跳变发现（主机 agent 随心跳另报现存的第一条序号，X1-3b）。
func Verify(dir string, cp *Checkpoint, o VerifyOptions) (*Report, error) {
	maxFile, maxTotal, err := limits(o.MaxFileBytes, o.MaxTotalBytes)
	if err != nil {
		return nil, err
	}
	segs, err := listSegments(dir)
	if err != nil {
		return nil, err
	}
	rep := &Report{Segments: len(segs)}
	problem := func(file string, ln int, seq int64, format string, a ...any) {
		rep.Problems = append(rep.Problems, Problem{File: file, Line: ln, Seq: seq, Reason: fmt.Sprintf(format, a...)})
	}
	var (
		prev     *Checkpoint // 上一条读得出的记录
		startGap *Checkpoint // 第一条记录之前缺失的部分：（它的序号 - 1, 它的 prev）
		firstAt  int         // 第一条记录在它的文件里的行号
		cpSeen   bool
		off      int64 // 下一行在整份日志里的起点
		heads    = map[int64]fileHead{}
		notes    []sizeCapNote
	)
	for si, s := range segs {
		lastSeg := si == len(segs)-1
		err := eachLine(s.path, func(l line) error {
			start := off
			off += l.size
			if !l.complete {
				if lastSeg {
					rep.TornTail = true
				} else {
					problem(s.name, l.no, 0, "incomplete line in a file that is not the newest")
				}
				return nil
			}
			if l.tooLong {
				problem(s.name, l.no, 0, "line longer than %d bytes", MaxRecordBytes)
				return nil
			}
			r, h, err := parseWithHash(l.data)
			if err != nil {
				problem(s.name, l.no, 0, "unreadable record: %v", err)
				return nil
			}
			rep.Records++
			if _, dup := heads[r.Seq]; l.no == 1 && !dup {
				heads[r.Seq] = fileHead{prev: r.Prev, off: start}
			}
			switch {
			case prev == nil:
				rep.First, firstAt = Checkpoint{Seq: r.Seq, Hash: h}, l.no
				if r.Seq == 1 && r.Prev != GenesisHash {
					problem(s.name, l.no, r.Seq, "first record does not start from the genesis hash")
				}
				if r.Seq > 1 {
					startGap = &Checkpoint{Seq: r.Seq - 1, Hash: r.Prev}
				}
			case r.Seq != prev.Seq+1 || r.Prev != prev.Hash:
				problem(s.name, l.no, r.Seq, "chain break: expected seq %d with prev %s, got seq %d with prev %s",
					prev.Seq+1, prev.Hash, r.Seq, r.Prev)
			}
			if r.Event == EventTruncated {
				var t Truncation
				dec := json.NewDecoder(bytes.NewReader(r.Data))
				dec.DisallowUnknownFields()
				if err := dec.Decode(&t); err != nil {
					problem(s.name, l.no, r.Seq, "unreadable truncation record: %v", err)
				} else {
					rep.Truncations = append(rep.Truncations, TruncationRecord{Seq: r.Seq, Truncation: t})
					if t.Reason == TruncSizeCap {
						notes = append(notes, sizeCapNote{seq: r.Seq, t: t, off: start})
					}
				}
			}
			if cp != nil && r.Seq == cp.Seq && !cpSeen {
				cpSeen = true
				if h == cp.Hash {
					rep.Checkpoint = CheckpointMatched
				} else {
					rep.Checkpoint = CheckpointMismatch
					problem(s.name, l.no, r.Seq, "checkpoint mismatch: reported hash %s, journal has %s", cp.Hash, h)
				}
			}
			prev = &Checkpoint{Seq: r.Seq, Hash: h}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if prev != nil {
		rep.Last = *prev
	}

	gapExplained := false
	if startGap != nil {
		var why string
		gapExplained, why = explainStartGap(*startGap, firstAt, heads, notes, sizeCapFloor(maxFile, maxTotal))
		if !gapExplained {
			problem("", 0, startGap.Seq+1, "records 1..%d are missing and %s", startGap.Seq, why)
		}
	}

	if cp != nil && !cpSeen {
		switch {
		case cp.Seq == 0:
			if cp.Hash == GenesisHash {
				rep.Checkpoint = CheckpointMatched
			} else {
				rep.Checkpoint = CheckpointMismatch
				problem("", 0, 0, "checkpoint at seq 0 must carry the genesis hash")
			}
		case prev == nil || cp.Seq > rep.Last.Seq:
			rep.Checkpoint = CheckpointBeyondEnd
			problem("", 0, cp.Seq, "journal ends at seq %d but a checkpoint at seq %d was reported: records were removed", rep.Last.Seq, cp.Seq)
		case startGap != nil && cp.Seq == startGap.Seq:
			// 检查点正好是缺失部分的最后一条：现存第一条记录的 prev 就是它的哈希，可以直接比对。
			if cp.Hash == startGap.Hash {
				rep.Checkpoint = CheckpointMatched
			} else {
				rep.Checkpoint = CheckpointMismatch
				problem("", 0, cp.Seq, "checkpoint mismatch: reported hash %s, the first retained record names %s", cp.Hash, startGap.Hash)
			}
		case cp.Seq < rep.First.Seq && gapExplained:
			rep.Checkpoint = CheckpointTruncated
		default:
			rep.Checkpoint = CheckpointMissing
			problem("", 0, cp.Seq, "the record at checkpoint seq %d is missing", cp.Seq)
		}
	}
	return rep, nil
}

// explainStartGap 判断链头的缺失（序号 1..gap.Seq，现存第一条记录的 prev 为 gap.Hash）有没有可信的
// size-cap 说明（见 Verify）；没有时返回原因。firstAt 是现存第一条记录在它的文件里的行号。
func explainStartGap(gap Checkpoint, firstAt int, heads map[int64]fileHead, notes []sizeCapNote, floor int64) (bool, string) {
	if firstAt != 1 {
		return false, fmt.Sprintf("the first retained record is on line %d of its file, but the size cap only drops whole files", firstAt)
	}
	why := "no truncation record explains it"
	for _, n := range notes {
		if n.t.DroppedThroughSeq < gap.Seq {
			continue
		}
		h, ok := heads[n.t.DroppedThroughSeq+1]
		switch {
		case !ok:
			why = fmt.Sprintf("the truncation record at seq %d names seq %d as the last dropped record, but seq %d does not start a file",
				n.seq, n.t.DroppedThroughSeq, n.t.DroppedThroughSeq+1)
		case h.prev != n.t.DroppedThroughHash:
			why = fmt.Sprintf("the truncation record at seq %d names hash %s for seq %d, but the journal has %s",
				n.seq, n.t.DroppedThroughHash, n.t.DroppedThroughSeq, h.prev)
		case n.off-h.off <= floor:
			why = fmt.Sprintf("the truncation record at seq %d follows only %d retained bytes; the size cap leaves more than %d",
				n.seq, n.off-h.off, floor)
		default:
			return true, ""
		}
	}
	return false, why
}
