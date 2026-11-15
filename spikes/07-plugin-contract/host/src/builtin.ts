import type { NavContribution } from '@matrspace/sdk';

export const builtinNav: NavContribution[] = [
  { type: 'nav', id: 'shell.home', scope: 'platform', title: 'shell.nav.home', path: '/', order: 0 },
  { type: 'nav', id: 'shell.overview', scope: 'platform', title: 'shell.nav.overview', path: '/overview', order: 10 },
  { type: 'nav', id: 'shell.gadgets', scope: 'platform', title: 'shell.nav.gadgets', path: '/gadgets', order: 100 },
];

export const shellMessages: Record<string, Record<string, string>> = {
  'zh-CN': {
    'shell.nav.home': '首页',
    'shell.nav.overview': '概览',
    'shell.nav.gadgets': 'Gadget',
  },
  en: {
    'shell.nav.home': 'Home',
    'shell.nav.overview': 'Overview',
    'shell.nav.gadgets': 'Gadgets',
  },
};
