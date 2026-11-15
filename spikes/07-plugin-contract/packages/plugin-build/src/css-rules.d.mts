// css-rules.mjs 的类型声明（端到端用例从 TypeScript 里导入它）。
export interface CssCheckResult {
  problems: string[];
  counts: { rules: number; selectors: number; atRules: Record<string, number>; varRefs: number };
}
export function pluginIdents(name: string): { name: string; sanitized: string; classPrefix: string };
export function checkPluginCss(cssText: string, options: { name: string; tokens?: Set<string> | null; file?: string }): CssCheckResult;
export function readTokenNames(cssText: string): Set<string>;
