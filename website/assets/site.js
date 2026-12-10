/*
 * MatrSpace 官网的少量脚本：给 <pre data-copy> 代码块加“复制”按钮。
 * 没有脚本时页面照常可读，只是没有复制按钮。不引外部资源。
 */
(function () {
  'use strict';

  var blocks = document.querySelectorAll('pre[data-copy]');
  if (!blocks.length) {
    return;
  }

  // 读屏软件用的提示区：复制结果在这里播报。
  var live = document.createElement('div');
  live.className = 'visually-hidden';
  live.setAttribute('role', 'status');
  live.setAttribute('aria-live', 'polite');
  document.body.appendChild(live);

  function fallbackCopy(text) {
    return new Promise(function (resolve, reject) {
      var area = document.createElement('textarea');
      area.value = text;
      area.setAttribute('readonly', '');
      area.style.position = 'fixed';
      area.style.top = '-1000px';
      area.style.opacity = '0';
      document.body.appendChild(area);
      area.select();
      var ok = false;
      try {
        ok = document.execCommand('copy');
      } catch (e) {
        ok = false;
      }
      document.body.removeChild(area);
      if (ok) {
        resolve();
      } else {
        reject(new Error('copy failed'));
      }
    });
  }

  function copyText(text) {
    if (navigator.clipboard && window.isSecureContext) {
      return navigator.clipboard.writeText(text).catch(function () {
        return fallbackCopy(text);
      });
    }
    return fallbackCopy(text);
  }

  Array.prototype.forEach.call(blocks, function (pre) {
    var wrap = document.createElement('div');
    wrap.className = 'code-wrap';
    pre.parentNode.insertBefore(wrap, pre);
    wrap.appendChild(pre);

    var what = pre.getAttribute('data-copy') || '代码';
    var button = document.createElement('button');
    button.type = 'button';
    button.className = 'copy-btn';
    button.textContent = '复制';
    button.setAttribute('aria-label', '复制' + what);
    wrap.appendChild(button);

    var timer = 0;
    button.addEventListener('click', function () {
      var text = pre.textContent.replace(/\s+$/, '');
      copyText(text).then(
        function () {
          button.textContent = '已复制';
          live.textContent = '已复制' + what;
        },
        function () {
          button.textContent = '复制失败';
          live.textContent = '复制失败，请手动选中文字复制';
        }
      );
      window.clearTimeout(timer);
      timer = window.setTimeout(function () {
        button.textContent = '复制';
      }, 2000);
    });
  });
})();
