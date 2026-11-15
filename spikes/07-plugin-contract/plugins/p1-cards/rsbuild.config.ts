import { definePluginConfig } from '@matrspace/plugin-build';

export default definePluginConfig({
  name: 'p1-cards',
  exposes: { './FleetPage': './src/FleetPage.tsx', './HealthCard': './src/HealthCard.tsx' },
});
