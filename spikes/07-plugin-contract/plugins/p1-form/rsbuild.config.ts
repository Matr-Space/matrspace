import { definePluginConfig } from '@matrspace/plugin-build';

export default definePluginConfig({
  name: 'p1-form',
  exposes: { './WizardPage': './src/WizardPage.tsx' },
});
