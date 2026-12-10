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

package authserver

import (
	"context"
	"errors"
	"slices"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	iamv1alpha1 "matrspace.com/matrspace/api/iam/v1alpha1"
	"matrspace.com/matrspace/internal/assertion"
)

// AuthenticatedGroup 是全部平台用户与平台服务账号都有的组（RFC 0001 §10.2）。
const AuthenticatedGroup = assertion.Prefix + "authenticated"

// UserName 返回用户 name 的平台主体名 matr:user:<名>（RFC 0001 §3.1）。
func UserName(name string) string { return assertion.Prefix + "user:" + name }

// Directory 从 hub 的缓存读用户、口令哈希与全局角色绑定。Reader 应是 controller-runtime 的缓存：
// 组在每个请求到达时现算（RFC 0001 §6.2、§10.4），不能每次直读 apiserver。
type Directory struct {
	Reader client.Reader
}

// ErrUnknownUser 表示用户不存在。
var ErrUnknownUser = errors.New("unknown user")

// User 返回用户对象。
func (d *Directory) User(ctx context.Context, name string) (*iamv1alpha1.User, error) {
	var u iamv1alpha1.User
	if err := d.Reader.Get(ctx, client.ObjectKey{Name: name}, &u); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, ErrUnknownUser
		}
		return nil, err
	}
	return &u, nil
}

// PasswordHash 返回本地用户的口令哈希；没有设口令时返回 ErrUnknownUser。
func (d *Directory) PasswordHash(ctx context.Context, name string) (string, error) {
	var s corev1.Secret
	key := client.ObjectKey{Namespace: iamv1alpha1.IdentityNamespace, Name: iamv1alpha1.LocalPasswordSecretName(name)}
	if err := d.Reader.Get(ctx, key, &s); err != nil {
		if apierrors.IsNotFound(err) {
			return "", ErrUnknownUser
		}
		return "", err
	}
	if s.Labels[iamv1alpha1.LabelLocalUser] != name {
		return "", ErrUnknownUser
	}
	h := string(s.Data[iamv1alpha1.LocalPasswordKey])
	if h == "" {
		return "", ErrUnknownUser
	}
	return h, nil
}

// GlobalRoles 返回用户被绑定的内置全局角色（按名字排序、去重）。
//
// TODO(RFC 0001 §10.1、§10.2)：用户组（Group）成员、企业空间与项目级角色的展开随 RBAC 编译实现补上。
// v0.3.0-alpha.1 只展开到内置全局角色：hub 上只有它们的规则随 chart 安装，impersonator 可模拟的组
// 清单也只含它们，展开出别的组会让 impersonation 整体被拒。
func (d *Directory) GlobalRoles(ctx context.Context, userName string) ([]string, error) {
	var list iamv1alpha1.GlobalRoleBindingList
	if err := d.Reader.List(ctx, &list); err != nil {
		return nil, err
	}
	var roles []string
	for i := range list.Items {
		b := &list.Items[i]
		if b.DeletionTimestamp != nil || !slices.Contains(iamv1alpha1.BuiltinGlobalRoles, b.Spec.RoleRef.Name) {
			continue
		}
		for _, s := range b.Spec.Subjects {
			if s.Kind == iamv1alpha1.SubjectUser && s.Name == userName {
				roles = append(roles, b.Spec.RoleRef.Name)
				break
			}
		}
	}
	slices.Sort(roles)
	return slices.Compact(roles), nil
}

// Groups 返回用户展开后的平台组：matr:authenticated 加各全局角色组。
func (d *Directory) Groups(ctx context.Context, userName string) ([]string, error) {
	roles, err := d.GlobalRoles(ctx, userName)
	if err != nil {
		return nil, err
	}
	groups := []string{AuthenticatedGroup}
	for _, r := range roles {
		groups = append(groups, iamv1alpha1.GlobalRoleGroup(r))
	}
	return groups, nil
}
