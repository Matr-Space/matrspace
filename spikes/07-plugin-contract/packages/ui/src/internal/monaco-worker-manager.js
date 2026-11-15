// monaco-worker-manager 2.0.1（monaco-yaml 5.5.1 经它创建 yaml worker）的主线程端，按 monaco-editor 0.56 起的接口重写。
//
// monaco-editor 0.56（2026-07）把公开的 editor.createWebWorker 改成只接受 { worker, host, keepIdleModels }，不再接受
// { moduleId, label, createData }。monaco-yaml 5.5.1（2026-06）早于这次改动，照旧传后者：worker 拿不到、
// createData 也没有送进 worker，页面报 "Missing requestHandler or method: doValidation"，YAML 的校验与补全都不工作。
// 与 CSP 无关（去掉 CSP 也一样）。
//
// 这里按 monaco 0.57 内部 createWebWorker 的做法（internal/common/workers.js）：经 MonacoEnvironment.getWorker 取 worker，
// 先发一条 "ignore"（worker 端用它完成初始化），再发 createData，然后交给 editor.createWebWorker。
// 构建时用别名把 'monaco-worker-manager' 指到本文件；worker 端（monaco-worker-manager/worker）不用改。
export function createWorkerManager(monaco, options) {
  let { createData, interval = 30_000, label, moduleId, stopWhenIdleFor = 120_000 } = options;
  let worker;
  let lastUsedTime = 0;
  let disposed = false;
  const stopWorker = () => {
    if (worker) {
      worker.dispose();
      worker = undefined;
    }
  };
  const intervalId = setInterval(() => {
    if (worker && Date.now() - lastUsedTime > stopWhenIdleFor) stopWorker();
  }, interval);
  return {
    dispose() {
      disposed = true;
      clearInterval(intervalId);
      stopWorker();
    },
    getWorker(...resources) {
      if (disposed) throw new Error('Worker manager has been disposed');
      lastUsedTime = Date.now();
      if (!worker) {
        const w = globalThis.MonacoEnvironment.getWorker(moduleId, label);
        w.postMessage('ignore');
        w.postMessage(createData);
        worker = monaco.editor.createWebWorker({ worker: w });
      }
      return worker.withSyncedResources(resources);
    },
    updateCreateData(newCreateData) {
      createData = newCreateData;
      stopWorker();
    },
  };
}
