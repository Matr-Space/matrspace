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
	// CheckpointMatched：检查点那条记录在，哈希相同。
	CheckpointMatched CheckpointResult = "Matched"
	// CheckpointTruncated：检查点早于现存的第一条记录，且有 truncated 记录说明那一段是按大小上限丢掉的。
	// 无法比对，但不算删改。
	CheckpointTruncated CheckpointResult = "Truncated"
	// CheckpointMismatch：检查点那条记录在，哈希不同：之前的记录被改过（整条链可能已重算）。
	CheckpointMismatch CheckpointResult = "Mismatch"
	// CheckpointMissing：检查点那条记录应当在却读不出，或检查点早于第一条记录而没有截断说明。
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
	// Truncations 是现存的 truncated 记录。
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

// Verify 重算 dir 里整条链并与检查点 cp（可为 nil）比对（实现规格 lifecycle §9.2.3
// journal.Verify(dir, checkpoint)）。只读，不取锁；只在读目录或文件出错时返回 error，链上的问题都在
// Report.Problems 里。
//
// 能发现的：读不出或非规范的行；序号或 prev 接不上（中间被改、被删、被插入）；链头缺失而没有截断
// 说明；与检查点对不上。本机 root 从改动点往后重算整条链时，链本身是自洽的，只有检查点能发现。
func Verify(dir string, cp *Checkpoint) (*Report, error) {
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
		cpSeen   bool
	)
	for si, s := range segs {
		lastSeg := si == len(segs)-1
		err := eachLine(s.path, func(l line) error {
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
			switch {
			case prev == nil:
				rep.First = Checkpoint{Seq: r.Seq, Hash: h}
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

	// 链头的缺失要有大小上限的截断说明：丢到的序号不小于缺失的最后一条；正好相等时哈希也要相同。
	explains := func(seq int64, hash string) bool {
		for _, t := range rep.Truncations {
			if t.Reason != TruncSizeCap || t.DroppedThroughSeq < seq {
				continue
			}
			if t.DroppedThroughSeq == seq && hash != "" && t.DroppedThroughHash != hash {
				continue
			}
			return true
		}
		return false
	}
	if startGap != nil && !explains(startGap.Seq, startGap.Hash) {
		problem("", 0, startGap.Seq+1, "records 1..%d are missing and no truncation record explains it", startGap.Seq)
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
		case cp.Seq < rep.First.Seq && explains(cp.Seq, ""):
			rep.Checkpoint = CheckpointTruncated
		default:
			rep.Checkpoint = CheckpointMissing
			problem("", 0, cp.Seq, "the record at checkpoint seq %d is missing", cp.Seq)
		}
	}
	return rep, nil
}
