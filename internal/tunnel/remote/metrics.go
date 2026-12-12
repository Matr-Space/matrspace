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

package remote

import (
	"errors"

	"github.com/prometheus/client_golang/prometheus"
)

// 拒绝新会话的原因（matr_tunnel_sessions_rejected_total 的 reason 标签）。
const (
	rejectUnauthenticated = "unauthenticated"
	rejectDuplicate       = "duplicate"
	rejectShuttingDown    = "shutting_down"
	rejectUpgrade         = "upgrade_failed"
)

// 会话结束的原因（matr_tunnel_sessions_closed_total 的 reason 标签）。
const (
	closeEnded    = "ended"        // 连接断开或读写出错
	closeStale    = "stale"        // 60 秒没有心跳，被同一身份的新连接替换
	closeRequest  = "closed"       // CloseSession（吊销、删除、ClusterIDConflict）
	closeProbe    = "probe_failed" // 连续的 /healthz 探测失败（inner.Prober）
	closeShutdown = "shutdown"     // 本副本退出
	// closeDuplicate：两个副本在会话登记经 peer 链路互通之前各自接受了同一个集群（疑似私钥被复制），按副本名
	// 让位的一方关掉自己的会话（Server.peerClaims）。
	closeDuplicate = "duplicate"
)

// 拨号结果（matr_tunnel_dials_total 的 result 标签）。
const (
	dialOK          = "ok"
	dialNoSession   = "no_session"
	dialFailed      = "failed"
	dialSessionLost = "session_lost"
)

// serverMetrics 是网关一侧隧道的指标（多集群规格 MC-07：原型的 Stats 改成 Prometheus 指标）。
type serverMetrics struct {
	accepted       prometheus.Counter
	rejected       *prometheus.CounterVec
	closed         *prometheus.CounterVec
	dials          *prometheus.CounterVec
	writeTimeouts  prometheus.Counter
	noWriteTimeout prometheus.Counter
	peerServed     prometheus.Counter
	registryDrops  prometheus.Counter
}

func newServerMetrics(reg prometheus.Registerer, sessions, peerLinks func() float64) *serverMetrics {
	m := &serverMetrics{
		accepted: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "matr_tunnel_sessions_accepted_total",
			Help: "Agent tunnel sessions accepted by this gateway replica.",
		}),
		rejected: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "matr_tunnel_sessions_rejected_total",
			Help: "Agent tunnel connections rejected by this gateway replica, by reason. reason=\"duplicate\" means another live session holds the same cluster identity (possibly a copied private key).",
		}, []string{"reason"}),
		closed: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "matr_tunnel_sessions_closed_total",
			Help: "Agent tunnel sessions that ended on this gateway replica, by reason. reason=\"duplicate\" means two replicas accepted the same cluster identity before their session registries synced (possibly a copied private key) and this replica closed its session.",
		}, []string{"reason"}),
		dials: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "matr_tunnel_dials_total",
			Help: "Dials to cluster agents through the tunnel, by path (local session or peer replica) and result.",
		}, []string{"path", "result"}),
		writeTimeouts: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "matr_tunnel_write_timeouts_total",
			Help: "Tunnel connection writes that hit the write timeout; each one ends its session or peer link.",
		}),
		noWriteTimeout: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "matr_tunnel_write_timeout_unavailable_total",
			Help: "Tunnel connections accepted on a listener not wrapped by remote.WrapListener; their writes have no timeout.",
		}),
		peerServed: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "matr_tunnel_peer_dials_served_total",
			Help: "Dials this replica made to its own sessions on behalf of peer replicas.",
		}),
		registryDrops: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "matr_tunnel_peer_registry_drops_total",
			Help: "Peer registry subscribers disconnected because they could not keep up.",
		}),
	}
	register(reg,
		m.accepted, m.rejected, m.closed, m.dials, m.writeTimeouts, m.noWriteTimeout, m.peerServed, m.registryDrops,
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "matr_tunnel_sessions",
			Help: "Agent tunnel sessions established on this gateway replica.",
		}, sessions),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "matr_tunnel_peer_links",
			Help: "Peer links from this gateway replica that are up and subscribed to the peer's session registry.",
		}, peerLinks),
	)
	return m
}

// connectorMetrics 是 agent 一侧隧道的指标。
type connectorMetrics struct {
	attempts      *prometheus.CounterVec
	writeTimeouts prometheus.Counter
}

func newConnectorMetrics(reg prometheus.Registerer, connected func() float64) *connectorMetrics {
	m := &connectorMetrics{
		attempts: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "matr_agent_tunnel_connect_attempts_total",
			Help: "Attempts by the agent to open its tunnel session to the hub, by result.",
		}, []string{"result"}),
		writeTimeouts: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "matr_agent_tunnel_write_timeouts_total",
			Help: "Tunnel writes on the agent side that hit the write timeout; each one ends the session.",
		}),
	}
	register(reg, m.attempts, m.writeTimeouts, prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "matr_agent_tunnel_connected",
		Help: "1 while the agent has a tunnel session to the hub, otherwise 0.",
	}, connected))
	return m
}

// register 在 reg 上注册收集器；reg 为空时不注册（测试与不导出指标的调用方）。同名收集器已注册时保留
// 已有的：一个进程里只有一个隧道服务端与一个连接器，重复只可能来自测试。
func register(reg prometheus.Registerer, cs ...prometheus.Collector) {
	if reg == nil {
		return
	}
	for _, c := range cs {
		if err := reg.Register(c); err != nil {
			var already prometheus.AlreadyRegisteredError
			if !errors.As(err, &already) {
				panic(err) // 名字或标签写错，属于程序错误
			}
		}
	}
}
