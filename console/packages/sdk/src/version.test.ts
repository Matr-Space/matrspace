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

import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { describe, expect, it } from 'vitest';

import { PLUGIN_API_VERSION } from './version';

const here = dirname(fileURLToPath(import.meta.url));

function readVersion(relativePath: string): string {
  const manifest = JSON.parse(readFileSync(join(here, relativePath), 'utf8')) as { version: string };
  return manifest.version;
}

function majorMinor(version: string): string {
  return version.split('.').slice(0, 2).join('.');
}

describe('PLUGIN_API_VERSION', () => {
  it('是 主.次.补丁 形式的 semver', () => {
    expect(PLUGIN_API_VERSION).toMatch(/^\d+\.\d+\.\d+$/);
  });

  it('主.次等于 @matrspace/sdk 的主.次（RFC 0003 §9.1）', () => {
    expect(majorMinor(PLUGIN_API_VERSION)).toBe(majorMinor(readVersion('../package.json')));
  });

  it('@matrspace/ui 与 SDK 同步发布同一个主.次（RFC 0003 §9.1）', () => {
    expect(majorMinor(readVersion('../../ui/package.json'))).toBe(majorMinor(readVersion('../package.json')));
  });

  it('1.0 之前为 0.x（总体设计 4.7）', () => {
    expect(PLUGIN_API_VERSION.startsWith('0.')).toBe(true);
  });
});
