package harness

import (
	"context"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"spike.local/authserverlib/internal/kstore"
	"spike.local/authserverlib/internal/spec"
)

func clientInNS() client.ListOption { return client.InNamespace(spec.Namespace) }

func labelsFor(user string) client.ListOption {
	return client.MatchingLabels{
		kstore.LabelUser:   kstore.LabelValue(spec.Subject(user)),
		kstore.LabelClient: kstore.LabelValue(spec.ClientMCP),
	}
}

func metav1Time(t time.Time) metav1.Time { return metav1.NewTime(t) }

// fastCount 用 limit=1 的 list 读对象数（remainingItemCount），不搬对象。
func fastCount(ctx context.Context, st *kstore.Store, l client.ObjectList) int {
	if err := st.Client().List(ctx, l, clientInNS(), client.Limit(1)); err != nil {
		return -1
	}
	n := meta.LenList(l)
	if lm, err := meta.ListAccessor(l); err == nil && lm.GetRemainingItemCount() != nil {
		n += int(*lm.GetRemainingItemCount())
	}
	return n
}

func countGrants(ctx context.Context, st *kstore.Store) int {
	l := &kstore.OAuthGrantList{}
	if err := st.Client().List(ctx, l, clientInNS()); err != nil {
		return -1
	}
	return len(l.Items)
}

func countCodes(ctx context.Context, st *kstore.Store) int {
	l := &kstore.OAuthAuthorizationCodeList{}
	if err := st.Client().List(ctx, l, clientInNS()); err != nil {
		return -1
	}
	return len(l.Items)
}

func countRevs(ctx context.Context, st *kstore.Store) int {
	l := &kstore.RevocationList{}
	if err := st.Client().List(ctx, l, clientInNS()); err != nil {
		return -1
	}
	return len(l.Items)
}
