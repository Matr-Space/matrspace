// 记录本页的 CSP 违规（securitypolicyviolation 事件），供端到端用例读取；网关另经 report-uri 落盘。
export interface CspViolation {
  directive: string;
  blockedURI: string;
  sourceFile: string;
  line: number;
  sample: string;
  disposition: string;
}

declare global {
  interface Window {
    __CSP_VIOLATIONS__?: CspViolation[];
  }
}

window.__CSP_VIOLATIONS__ = [];
document.addEventListener('securitypolicyviolation', (e) => {
  window.__CSP_VIOLATIONS__?.push({
    directive: e.effectiveDirective,
    blockedURI: e.blockedURI,
    sourceFile: e.sourceFile,
    line: e.lineNumber,
    sample: e.sample,
    disposition: e.disposition,
  });
});
