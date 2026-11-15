import { definePluginConfig } from '@matrspace/plugin-build';

export default definePluginConfig({
  name: 'p1-list',
  exposes: {
    './WidgetsPage': './src/WidgetsPage.tsx',
    './GadgetTab': './src/GadgetTab.tsx',
  },
});
