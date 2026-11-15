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

// 控制台 workspace 的 ESLint 配置（flat config），在 console/ 下运行一次覆盖全部包。

import js from '@eslint/js';
import { defineConfig, globalIgnores } from 'eslint/config';
import reactHooks from 'eslint-plugin-react-hooks';
import globals from 'globals';
import tseslint from 'typescript-eslint';

export default defineConfig(
  globalIgnores(['**/node_modules/', '**/dist/', '**/coverage/', '**/.rsbuild/', '**/@mf-types/']),

  js.configs.recommended,
  tseslint.configs.strictTypeChecked,
  tseslint.configs.stylisticTypeChecked,
  {
    languageOptions: {
      parserOptions: {
        projectService: true,
        tsconfigRootDir: import.meta.dirname,
      },
    },
    rules: {
      '@typescript-eslint/no-unused-vars': ['error', { argsIgnorePattern: '^_', varsIgnorePattern: '^_' }],
      '@typescript-eslint/restrict-template-expressions': ['error', { allowNumber: true }],
      '@typescript-eslint/consistent-type-imports': ['error', { fixStyle: 'inline-type-imports' }],
    },
  },

  // 浏览器代码
  {
    files: ['apps/*/src/**/*.{ts,tsx}', 'packages/*/src/**/*.{ts,tsx}'],
    extends: [reactHooks.configs.flat.recommended],
    languageOptions: {
      globals: globals.browser,
    },
  },

  // 设计系统的底座只在 @matrspace/ui 内使用，不向外暴露（总体设计 4.8）。
  // SDK 不依赖任何路由库，路由原语基于宿主注入的实现（RFC 0003 §9.6）。
  {
    files: ['apps/**/*.{ts,tsx}', 'packages/sdk/**/*.{ts,tsx}'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              group: ['radix-ui', 'radix-ui/*', '@radix-ui/*'],
              message: '底座只在 @matrspace/ui 内使用；请用 @matrspace/ui 导出的组件。',
            },
          ],
        },
      ],
    },
  },
  {
    files: ['packages/sdk/**/*.{ts,tsx}'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              group: ['radix-ui', 'radix-ui/*', '@radix-ui/*'],
              message: '底座只在 @matrspace/ui 内使用。',
            },
            {
              group: ['@tanstack/react-router', '@tanstack/react-router/*'],
              message: '路由库不进插件 API（RFC 0003 §9.6）；SDK 不直接依赖宿主内部的路由库。',
            },
          ],
        },
      ],
    },
  },

  // 构建与测试的配置文件、端到端用例在 Node 里运行
  {
    files: ['**/*.config.{ts,js,mjs}', '**/test/**/*.ts', 'apps/*/e2e/**/*.ts'],
    languageOptions: {
      globals: globals.node,
    },
  },

  // 不在任何 tsconfig 里的 JS 文件不做类型感知的检查
  {
    files: ['**/*.{js,mjs,cjs}'],
    extends: [tseslint.configs.disableTypeChecked],
  },
);
