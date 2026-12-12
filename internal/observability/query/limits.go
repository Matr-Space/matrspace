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

package query

import (
	"container/list"
	"context"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// maxTrackedUsers 是同时记着令牌桶的用户数上限。超出时淘汰最久没有请求的用户：他下次请求拿到一个
// 新的满桶，多给的至多是一次突发，换来内存有界（用户数不受网关控制）。
const maxTrackedUsers = 10000

// userLimiters 是按用户的令牌桶（obs §4.5 第 9 步：每秒 5 个、突发 20 个，键是用户 UID）。
type userLimiters struct {
	limit rate.Limit
	burst int
	max   int

	mu    sync.Mutex
	order *list.List // 前端是最近用过的
	byKey map[string]*list.Element
}

type userLimiter struct {
	key string
	l   *rate.Limiter
}

func newUserLimiters(qps float64, burst, maxUsers int) *userLimiters {
	return &userLimiters{
		limit: rate.Limit(qps), burst: burst, max: maxUsers,
		order: list.New(), byKey: make(map[string]*list.Element),
	}
}

// allow 从 key 的令牌桶里取一个令牌；取不到返回 false。查找、新建与淘汰在同一把锁里，同一用户的并发
// 请求不会各建一个桶。
func (u *userLimiters) allow(key string, now time.Time) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if e, ok := u.byKey[key]; ok {
		u.order.MoveToFront(e)
		return e.Value.(*userLimiter).l.AllowN(now, 1)
	}
	l := rate.NewLimiter(u.limit, u.burst)
	u.byKey[key] = u.order.PushFront(&userLimiter{key: key, l: l})
	for u.order.Len() > u.max {
		oldest := u.order.Back()
		u.order.Remove(oldest)
		delete(u.byKey, oldest.Value.(*userLimiter).key)
	}
	return l.AllowN(now, 1)
}

// semaphore 是全局的并发上限（obs §4.5 第 9 步：同时至多 8 个后端查询，排队至多 2 秒）。
type semaphore struct {
	slots chan struct{}
	wait  time.Duration
}

func newSemaphore(n int, wait time.Duration) *semaphore {
	return &semaphore{slots: make(chan struct{}, n), wait: wait}
}

// acquire 占一个位置，等待至多 wait；请求被取消或等不到时返回 false。占到的位置要用 release 还回。
func (s *semaphore) acquire(ctx context.Context) bool {
	select {
	case s.slots <- struct{}{}:
		return true
	default:
	}
	t := time.NewTimer(s.wait)
	defer t.Stop()
	select {
	case s.slots <- struct{}{}:
		return true
	case <-t.C:
		return false
	case <-ctx.Done():
		return false
	}
}

func (s *semaphore) release() { <-s.slots }
