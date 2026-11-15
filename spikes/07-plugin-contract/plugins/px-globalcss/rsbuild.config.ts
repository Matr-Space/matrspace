import { definePluginConfig } from '@matrspace/plugin-build';

export default definePluginConfig({
  name: 'px-globalcss',
  exposes: { './GlobalCssPage': './src/GlobalCssPage.tsx' },
});
