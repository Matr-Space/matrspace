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

// 以下为验证 7 的原型补充（不在脚手架里）。
export {
  Badge,
  Card,
  DescriptionList,
  Grid,
  Notice,
  Spinner,
  Steps,
  Text,
  type BadgeProps,
  type CardProps,
  type DescriptionItem,
  type DescriptionListProps,
  type GridColumns,
  type GridGap,
  type GridProps,
  type NoticeProps,
  type SpinnerProps,
  type StepsProps,
  type TextProps,
  type TextSize,
  type TextTone,
  type Tone,
} from './components/primitives';
export { Tabs, type TabItem, type TabsProps } from './components/tabs';
export { Table, type TableColumn, type TableProps } from './components/table';
export {
  Checkbox,
  Field,
  Select,
  Textarea,
  TextInput,
  type CheckboxProps,
  type FieldProps,
  type SelectOption,
  type SelectProps,
  type TextareaProps,
  type TextInputProps,
} from './components/form';
export { SchemaForm, type JsonSchema, type SchemaFormProps } from './components/schema-form';
export { YamlEditor, type YamlEditorMarker, type YamlEditorProps } from './components/yaml-editor';

/** 本模块实例的随机标识，用来核对插件拿到的是宿主的单例（RFC 0003 §9.2）。 */
export const uiInstanceId: string = Math.random().toString(36).slice(2);

/**
 * 副本标记（RFC 0003 §9.2，验证 7 复核后补）：本包的代码被打进某个产物时，下面这个字符串一定留在产物里——
 * 入口文件列在 package.json 的 sideEffects 里，摇树不会跳过它，压缩器也不会删掉有副作用的语句。
 * 控制器在插件的 JS 产物里找它，判断插件是否带了自己的副本（不依赖可能被摇树去掉的函数或报错文字）。
 * 运行时同时计数：同一页面里本包被求值了几次，宿主可以据此发现插件带进来的第二份。
 */
const copies = ((globalThis as { __MATR_MODULE_COPIES__?: Record<string, number> }).__MATR_MODULE_COPIES__ ??= {});
copies['matr-module-copy:@matrspace/ui'] = (copies['matr-module-copy:@matrspace/ui'] ?? 0) + 1;
