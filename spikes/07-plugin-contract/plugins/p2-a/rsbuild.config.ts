import { definePluginConfig } from '@matrspace/plugin-build';

// 第二条样式路：默认用与宿主相同的 Tailwind 4.3.5；SPIKE_PLUGIN_TW 可改成别的工具链版本（版本矩阵用例）。
export default definePluginConfig({
  name: 'p2-a',
  exposes: { './Page': './src/Page.tsx' },
  tailwind: '4.3.5',
});
