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

import { gatewayPaths } from '@matrspace/sdk';

/*
 * 登录与登出的路径（契约）：登录页由网关渲染，不属于控制台的 SPA。
 * 控制台只负责把用户整页带到 /login?then=<当前页面>，登录成功后网关 303 回 then。
 */

export const sessionPaths = {
  login: '/login',
  logout: '/logout',
  userinfo: '/oauth/userinfo',
} as const;

/** 控制台的首页：then 的缺省值。 */
const consoleHome = `${gatewayPaths.console}/`;

/**
 * 登录页的地址。then 只接受 /console/ 之下的相对路径（网关同样校验）；当前页面不在控制台之下时回到控制台首页。
 * 查询串保留（列表页的命名空间筛选等），片段不带。
 */
export function loginUrl(pathname: string, search = ''): string {
  let then: string;
  if (pathname === gatewayPaths.console) {
    then = consoleHome + search;
  } else if (pathname.startsWith(consoleHome)) {
    then = pathname + search;
  } else {
    then = consoleHome;
  }
  return `${sessionPaths.login}?then=${encodeURIComponent(then)}`;
}

let redirecting = false;

/**
 * 整页跳到登录页。同一页面里多个请求同时得到 401 时只跳一次。
 * assign 供测试替换。
 */
export function redirectToLogin(
  location: Pick<Location, 'pathname' | 'search'> = window.location,
  assign: (url: string) => void = (url) => {
    window.location.assign(url);
  },
): void {
  if (redirecting) {
    return;
  }
  redirecting = true;
  assign(loginUrl(location.pathname, location.search));
}

/** 只供测试：复位“已经在跳转”的标记。 */
export function resetRedirectForTest(): void {
  redirecting = false;
}
