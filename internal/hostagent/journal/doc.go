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

// Package journal 是主机 agent 的本地审计（/var/lib/matr-hostagent/journal/；RFC 0004 §5.8；
// 实现规格 lifecycle §9.2.3）。
//
// 格式：每行一条 JSON 记录（UTF-8，以 \n 结尾），字段依次为
//
//	{"seq":n,"time":"<RFC 3339，UTC>","prev":"sha256:<hex>","event":"<事件>","data":{…}}
//
// 每条记录带序号与前一条的哈希，形成链：hash_n = SHA-256(prev_n ‖ 去掉 prev 字段之后的规范 JSON)，
// prev_n = hash_{n-1}，第一条的 prev 是 GenesisHash。“规范 JSON”就是本包写出的字节：encoding/json
// 按结构体字段顺序编码、data 压缩且转义 HTML 字符。校验时把每行重新编码，与原行逐字节比对，不一致
// 即视为被改过，所以哈希只依赖记录的值，不依赖空白或键序之类的写法。
//
// 为什么这样设计：
//
//   - 审计只作记录，不作判定依据（判定用的状态在 internal/hostagent/state）。所以审计损坏不让 agent
//     停下：打开时发现最后一行写到一半（崩溃），截掉那半行并记一条 truncated；发现完整的最后一行
//     读不出（被改或磁盘损坏），原文件留作证据，换一个新文件从最后一条可读的记录接着写，同样记一条
//     truncated。
//   - 检查点。agent 随心跳把最新的（序号, 哈希）上报到 Host.status.agent.journal，hub 把它写进 hub
//     之外的审计输出。本机 root 可以删除日志，也可以从改动点往后重算整条链，但重算出的链与此前上报过
//     的检查点对不上（Verify）。
//   - 大小上限。单个文件到 16 MiB 换下一个（000001.log、000002.log……），总量超过 256 MiB 时先写一条
//     truncated（说明丢到哪个序号、那条的哈希），再从最旧的文件删起。截断不影响任何判定。Verify 只用
//     大小上限写得出的说明解释链头缺失的部分（现存的链从某个文件的第一行开始、与说明里的序号和哈希
//     接得上、说明之前留下的字节数够多，见 Verify），其余的缺失按删改报告。本机 root 删掉旧文件再补一条
//     伪造的说明，要先补足大小上限才会删文件的那么多记录，与反复追加记录把旧文件挤掉没有区别；这种
//     冲掉审计的做法只能由 hub 从检查点的序号跳变看出（主机 agent 随心跳另报现存的第一条序号，X1-3b）。
//   - 跨进程。常驻 agent 与本机管理员命令都会追加；每次追加在 journal.lock 的 flock 排他锁下，
//     从盘上的最后一行取链头（文件没变时用缓存），两个写入者不会分叉出两条链。
//   - 每条记录同时写一份到 journald（SYSLOG_IDENTIFIER=matr-hostagent），便于用户自己的日志采集；
//     那一份失败不影响本地审计。
//
// 支持包采集与重算整条链属于 v0.6 的 CollectDiagnostics；本包提供它要用的 Verify。
package journal
