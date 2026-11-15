package kstore

import (
	"context"
	"fmt"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// LaggedReader 模拟“落后 lag 的 informer 缓存”：它 watch 授权码与授权记录，Get 只返回至少 lag 之前观察到的版本。
// 只用于对照实验：证明读取路径一旦走缓存，跨副本的兑换与轮换会出错（RFC 0001 §8.2 的读取路径一段）。
type LaggedReader struct {
	lag  time.Duration
	mu   sync.Mutex
	hist map[string][]laggedEntry
}

type laggedEntry struct {
	at      time.Time
	obj     client.Object
	deleted bool
}

// NewLaggedReader 启动 watch，直到 ctx 结束。
func NewLaggedReader(ctx context.Context, cfg *rest.Config, ns string, lag time.Duration) (*LaggedReader, error) {
	wc, err := client.NewWithWatch(cfg, client.Options{Scheme: NewScheme()})
	if err != nil {
		return nil, err
	}
	r := &LaggedReader{lag: lag, hist: map[string][]laggedEntry{}}
	for _, l := range []client.ObjectList{&OAuthAuthorizationCodeList{}, &OAuthGrantList{}} {
		w, err := wc.Watch(ctx, l, client.InNamespace(ns))
		if err != nil {
			return nil, err
		}
		go r.consume(ctx, w)
	}
	return r, nil
}

func laggedKey(kind, name string) string { return kind + "/" + name }

func (r *LaggedReader) consume(ctx context.Context, w watch.Interface) {
	defer w.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-w.ResultChan():
			if !ok {
				return
			}
			obj, ok := ev.Object.(client.Object)
			if !ok {
				continue
			}
			kind := fmt.Sprintf("%T", obj)
			r.mu.Lock()
			k := laggedKey(kind, obj.GetName())
			r.hist[k] = append(r.hist[k], laggedEntry{at: time.Now(), obj: obj, deleted: ev.Type == watch.Deleted})
			r.mu.Unlock()
		}
	}
}

// Get 返回至少 lag 之前观察到的最新版本。
func (r *LaggedReader) Get(_ context.Context, key client.ObjectKey, obj client.Object, _ ...client.GetOption) error {
	kind := fmt.Sprintf("%T", obj)
	cutoff := time.Now().Add(-r.lag)
	r.mu.Lock()
	defer r.mu.Unlock()
	var found *laggedEntry
	for i, e := range r.hist[laggedKey(kind, key.Name)] {
		if e.at.After(cutoff) {
			break
		}
		found = &r.hist[laggedKey(kind, key.Name)][i]
	}
	gr := schema.GroupResource{Group: GroupVersion.Group, Resource: kind}
	if found == nil || found.deleted {
		return apierrors.NewNotFound(gr, key.Name)
	}
	switch dst := obj.(type) {
	case *OAuthAuthorizationCode:
		*dst = *found.obj.(*OAuthAuthorizationCode).DeepCopyObject().(*OAuthAuthorizationCode)
	case *OAuthGrant:
		*dst = *found.obj.(*OAuthGrant).DeepCopyObject().(*OAuthGrant)
	default:
		return apierrors.NewNotFound(gr, key.Name)
	}
	return nil
}

// List 不支持。
func (r *LaggedReader) List(context.Context, client.ObjectList, ...client.ListOption) error {
	return fmt.Errorf("LaggedReader: List not supported")
}
