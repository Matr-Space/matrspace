// 第一条样式路的样式产物核对（RFC 0003 §9.7；验证 7 复核后从 check.mjs 拆出并补齐 at 规则与变量）。
// 控制器安装时（check.mjs）与构建预设构建后（postbuild.mjs）用同一套规则，只读 CSS 文本，不执行任何代码。
//
// 要保证的是“插件的样式只作用于插件自己加了类名的元素，不改宿主与别的插件”。逐条：
//   选择器   每个复合选择器（组合符之间的一段）在括号外都带 .<插件名>__ 的类；所以 `.p1_list__a div`、
//            `.p1_list__a > *`、`:root`、`body` 都不行——宿主组件不接受 className，插件的类到不了宿主元素上。
//            `&`（CSS 嵌套）视为父规则，父规则已按同一条核对。
//   at 规则  白名单：@media、@supports、@container、@starting-style 递归核对其中的规则；
//            @font-face 的 font-family、@keyframes 的名字必须以插件名开头（两者是全局的名字空间）；
//            其余一律拒绝，含 @property（全局注册自定义属性，可改宿主变量的初值与继承）、@layer（改级联层顺序）、
//            @import、@namespace、@page、@counter-style、@font-feature-values、@font-palette-values、@scope、
//            @view-transition、@position-try 与不认识的 at 规则。@charset 放行。
//   自定义属性  只能声明以插件名开头的（--p1_list__x、--p1-list-x）；不能声明 --matr-* 或别的名字
//            （在插件元素上改设计令牌会改到其中渲染的宿主组件）。
//   var()    只能引用设计令牌 --matr-*（给了宿主令牌清单时还要在清单里）或插件自己的自定义属性。
// 不检查的：字面的颜色与长度（允许）；animation-name 引用宿主的 @keyframes（只读，允许）；url() 的目标（由 CSP 管）。
import postcss from 'postcss';

const ALLOWED_RECURSE = new Set(['media', 'supports', 'container', 'starting-style']);
const KEYFRAMES = new Set(['keyframes', '-webkit-keyframes']);

/** 插件名的两种写法：原样（p1-list）与类名里的写法（p1_list）。 */
export function pluginIdents(name) {
  const sanitized = name.replace(/[^a-zA-Z0-9]/g, '_');
  return { name, sanitized, classPrefix: `.${sanitized}__` };
}

function startsWithPluginName(value, ids) {
  const v = value.replace(/^['"]|['"]$/g, '');
  return [ids.name, ids.sanitized].some((n) => v.startsWith(`${n}-`) || v.startsWith(`${n}_`));
}

/** 按顶层逗号切分（括号与引号里的逗号不算）。 */
function splitTop(text, seps) {
  const out = [];
  let depth = 0;
  let quote = null;
  let cur = '';
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (quote !== null) {
      cur += c;
      if (c === '\\') {
        cur += text[++i] ?? '';
      } else if (c === quote) quote = null;
      continue;
    }
    if (c === '"' || c === "'") quote = c;
    else if (c === '(' || c === '[') depth++;
    else if (c === ')' || c === ']') depth--;
    if (depth === 0 && seps(c)) {
      out.push(cur);
      cur = '';
      continue;
    }
    cur += c;
  }
  out.push(cur);
  return out.map((s) => s.trim()).filter((s) => s !== '');
}

/** 去掉括号与方括号里的内容，只留复合选择器的顶层部分。 */
function topLevel(compound) {
  let depth = 0;
  let out = '';
  for (const c of compound) {
    if (c === '(' || c === '[') depth++;
    if (depth === 0) out += c;
    if (c === ')' || c === ']') depth--;
  }
  return out;
}

function checkSelector(selector, ids, problems, at) {
  for (const complex of splitTop(selector, (c) => c === ',')) {
    // 组合符：空白、>、+、~（括号外）
    const compounds = splitTop(complex, (c) => c === ' ' || c === '>' || c === '+' || c === '~' || c === '\n' || c === '\t');
    for (const compound of compounds) {
      const top = topLevel(compound);
      if (top.includes('&')) continue;
      if (!top.includes(ids.classPrefix)) {
        problems.push(`${at} selector "${complex}": part "${compound}" has no ${ids.classPrefix} class`);
        break;
      }
    }
  }
}

/**
 * 核对一份 CSS 文本。返回 { problems, counts }：problems 为空即通过。
 * tokens：宿主的设计令牌名集合（含 --matr- 前缀）；不给就只核对前缀。
 */
export function checkPluginCss(cssText, { name, tokens = null, file = '' }) {
  const ids = pluginIdents(name);
  const problems = [];
  const counts = { rules: 0, selectors: 0, atRules: {}, varRefs: 0 };
  const where = (node) => `${file}${node.source?.start ? `:${node.source.start.line}:${node.source.start.column}` : ''}`;
  let root;
  try {
    root = postcss.parse(cssText, { from: file || undefined });
  } catch (e) {
    return { problems: [`${file}: CSS does not parse: ${e.message}`], counts };
  }

  const checkDecl = (decl) => {
    if (decl.prop.startsWith('--') && !startsWithPluginName(decl.prop.slice(2), ids)) {
      problems.push(`${where(decl)} declares custom property ${decl.prop} (only ${ids.name}-* / ${ids.sanitized}__* allowed)`);
    }
    for (const m of decl.value.matchAll(/var\(\s*(--[A-Za-z0-9_-]+)/g)) {
      counts.varRefs++;
      const v = m[1];
      if (v.startsWith('--matr-')) {
        if (tokens !== null && !tokens.has(v)) problems.push(`${where(decl)} references unknown design token ${v}`);
      } else if (!startsWithPluginName(v.slice(2), ids)) {
        problems.push(`${where(decl)} references ${v} (only --matr-* tokens or the plugin's own properties)`);
      }
    }
  };

  const walk = (container, inKeyframes) => {
    for (const node of container.nodes ?? []) {
      if (node.type === 'comment') continue;
      if (node.type === 'decl') {
        checkDecl(node);
        continue;
      }
      if (node.type === 'rule') {
        if (inKeyframes) {
          for (const n of node.nodes ?? []) if (n.type === 'decl') checkDecl(n);
          continue;
        }
        counts.rules++;
        counts.selectors += splitTop(node.selector, (c) => c === ',').length;
        checkSelector(node.selector, ids, problems, where(node));
        walk(node, false);
        continue;
      }
      if (node.type === 'atrule') {
        const at = node.name.toLowerCase();
        counts.atRules[at] = (counts.atRules[at] ?? 0) + 1;
        if (at === 'charset') continue;
        if (ALLOWED_RECURSE.has(at)) {
          walk(node, false);
          continue;
        }
        if (KEYFRAMES.has(at)) {
          if (!startsWithPluginName(node.params.trim(), ids)) problems.push(`${where(node)} @${at} ${node.params} (name must start with the plugin name)`);
          walk(node, true);
          continue;
        }
        if (at === 'font-face') {
          const fam = (node.nodes ?? []).find((n) => n.type === 'decl' && n.prop.toLowerCase() === 'font-family');
          if (fam === undefined || !startsWithPluginName(fam.value.trim(), ids)) {
            problems.push(`${where(node)} @font-face font-family ${fam?.value ?? '(none)'} (must start with the plugin name)`);
          }
          continue;
        }
        problems.push(`${where(node)} @${at}${node.params ? ` ${node.params}` : ''} is not allowed`);
      }
    }
  };
  walk(root, false);
  return { problems, counts };
}

/** 从宿主的 tokens.css 读出设计令牌名。 */
export function readTokenNames(cssText) {
  return new Set([...cssText.matchAll(/(--matr-[A-Za-z0-9_-]+)\s*:/g)].map((m) => m[1]));
}
