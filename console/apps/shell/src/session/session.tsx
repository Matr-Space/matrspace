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

import { ApiError, useI18n, type HttpClient } from '@matrspace/sdk';
import { Button, Callout } from '@matrspace/ui';
import { useQuery } from '@tanstack/react-query';
import { createContext, useContext, useMemo, type ReactNode } from 'react';

import type { UserInfo } from '../api/iam';
import { ErrorView } from '../components/error-view';
import { sessionPaths } from './login';

/*
 * 登录态（契约）：启动时 GET /oauth/userinfo，200 即已登录；401 时 HTTP 客户端的 onUnauthorized 已经整页
 * 跳往 /login?then=<当前页面>，这里只显示“正在跳转”。浏览器只持有 HttpOnly 的会话 cookie。
 * TODO(RFC 0003 §9.3)：认证上下文进入 SDK 后，插件经 SDK 读取当前用户；登出仍只由宿主提供。
 */

export interface Session {
  user: UserInfo;
  /** POST /logout（带 CSRF 头），成功后整页跳到 /login。 */
  logout: () => Promise<void>;
}

const SessionContext = createContext<Session | null>(null);

export function useSession(): Session {
  const session = useContext(SessionContext);
  if (session === null) {
    throw new Error('useSession must be used within a SessionGate');
  }
  return session;
}

export interface SessionGateProps {
  http: HttpClient;
  /** 登出成功后的跳转，供测试替换。 */
  onLoggedOut?: () => void;
  children?: ReactNode;
}

function FullPage({ children }: { children: ReactNode }) {
  return (
    <div className="flex min-h-screen items-center justify-center bg-bg p-6 text-fg">
      <div className="flex w-full max-w-lg flex-col gap-4">{children}</div>
    </div>
  );
}

/** 读取当前用户；未登录时等待跳转，其他错误给出重试。已登录才渲染子树。 */
export function SessionGate({ http, onLoggedOut, children }: SessionGateProps) {
  const { t } = useI18n();
  const query = useQuery({
    queryKey: ['session', 'userinfo'],
    queryFn: ({ signal }) => http.get<UserInfo>(sessionPaths.userinfo, { signal }),
    staleTime: Infinity,
  });

  const session = useMemo<Session | null>(
    () =>
      query.data === undefined
        ? null
        : {
            user: query.data,
            logout: async () => {
              await http.request('POST', sessionPaths.logout);
              (
                onLoggedOut ??
                (() => {
                  window.location.assign(sessionPaths.login);
                })
              )();
            },
          },
    [query.data, http, onLoggedOut],
  );

  if (query.isPending) {
    return (
      <FullPage>
        <p className="text-center text-md text-fg-muted">{t('shell.session.loading')}</p>
      </FullPage>
    );
  }
  if (query.error !== null) {
    if (query.error instanceof ApiError && query.error.status === 401) {
      return (
        <FullPage>
          <Callout
            title={t('shell.session.redirecting')}
            actions={
              <Button asChild variant="primary" size="sm">
                <a href={sessionPaths.login}>{t('shell.session.login')}</a>
              </Button>
            }
          />
        </FullPage>
      );
    }
    return (
      <FullPage>
        <ErrorView
          error={query.error}
          title={t('shell.session.failed')}
          onRetry={() => {
            void query.refetch();
          }}
        />
      </FullPage>
    );
  }
  return <SessionContext value={session}>{children}</SessionContext>;
}
