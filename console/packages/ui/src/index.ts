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

/**
 * @matrspace/ui：控制台的设计系统，由宿主作为单例共享（总体设计 4.8；RFC 0003 §9.2、§9.3）。
 *
 * - 底座是 Radix，只在包内使用；这里导出的类型与组件都不带底座的 API，日后可以更换底座。
 * - 本包的导出、设计令牌（tokens.css）与布局原语属于版本化的插件 API；
 *   版本的主.次与 @matrspace/sdk 同步（RFC 0003 §9.1）。
 *
 * TODO(总体设计 4.8)：表格（TanStack Table）、表单、对话框、通知等组件随通用资源浏览器补齐。
 * TODO(RFC 0003 §9.3，决定 H-6)：入口加副本标记 matr-module-copy:@matrspace/ui，并把入口列入
 * package.json 的 sideEffects（现只列 CSS）。
 */

export { Button, type ButtonProps, type ButtonSize, type ButtonVariant } from './components/button';
export { Page, type PageProps } from './components/page';
export {
  Stack,
  type StackAlign,
  type StackDirection,
  type StackElement,
  type StackGap,
  type StackJustify,
  type StackProps,
} from './components/stack';
export { designTokens, tokenVar, type DesignToken } from './tokens';
