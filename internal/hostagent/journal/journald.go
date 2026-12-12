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
	"net"
	"strconv"
	"sync"
	"time"
)

// DefaultJournaldSocket 是 systemd-journald 原生协议的套接字。
const DefaultJournaldSocket = "/run/systemd/journal/socket"

// SyslogIdentifier 是写进 journald 的 SYSLOG_IDENTIFIER（实现规格 lifecycle §9.2.3）。
const SyslogIdentifier = "matr-hostagent"

// journaldWriteTimeout 是一次发送的上限：journald 堵住时宁可丢这一份，也不拖住本地审计的写入者。
const journaldWriteTimeout = 200 * time.Millisecond

// JournaldMirror 按 journald 原生协议（unixgram 数据报，每行 KEY=VALUE）把每条记录再写一份到
// journald：MESSAGE 是记录那一行，另带 SYSLOG_IDENTIFIER、PRIORITY 与 MATR_JOURNAL_{SEQ,EVENT,HASH}，
// 便于用户的日志采集按字段过滤。连接按需建立，失败后下一条再重连；失败只交给 OnError，不影响本地审计。
type JournaldMirror struct {
	// Socket 是 journald 的套接字路径；空为 DefaultJournaldSocket。
	Socket string
	// OnError 在发送失败时被调用（可为 nil），调用方一般只记一次日志。
	OnError func(error)

	mu   sync.Mutex
	conn net.Conn
}

// Mirror 实现 Mirror。
func (m *JournaldMirror) Mirror(r *Record, line []byte, hash string) {
	msg := journaldMessage(r, line, hash)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conn == nil {
		sock := m.Socket
		if sock == "" {
			sock = DefaultJournaldSocket
		}
		c, err := net.Dial("unixgram", sock)
		if err != nil {
			m.fail(err)
			return
		}
		m.conn = c
	}
	_ = m.conn.SetWriteDeadline(time.Now().Add(journaldWriteTimeout))
	if _, err := m.conn.Write(msg); err != nil {
		_ = m.conn.Close()
		m.conn = nil
		m.fail(err)
	}
}

// Close 关闭到 journald 的连接。
func (m *JournaldMirror) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conn == nil {
		return nil
	}
	err := m.conn.Close()
	m.conn = nil
	return err
}

func (m *JournaldMirror) fail(err error) {
	if m.OnError != nil {
		m.OnError(err)
	}
}

// journaldMessage 组出一个原生协议的数据报。记录那一行是压缩的 JSON，不含换行，所以每个字段都能用
// “KEY=VALUE\n”的简单形式。
func journaldMessage(r *Record, line []byte, hash string) []byte {
	var b bytes.Buffer
	field := func(k string, v []byte) {
		b.WriteString(k)
		b.WriteByte('=')
		b.Write(v)
		b.WriteByte('\n')
	}
	field("MESSAGE", line)
	field("PRIORITY", []byte("6"))
	field("SYSLOG_IDENTIFIER", []byte(SyslogIdentifier))
	field("MATR_JOURNAL_SEQ", []byte(strconv.FormatInt(r.Seq, 10)))
	field("MATR_JOURNAL_EVENT", []byte(r.Event))
	field("MATR_JOURNAL_HASH", []byte(hash))
	return b.Bytes()
}
