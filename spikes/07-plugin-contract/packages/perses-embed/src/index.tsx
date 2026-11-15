// Perses 看板组件作为宿主内部依赖（RFC 0003 §10.4、§17 验证 7 第 5 点）。
//
// - 只由宿主使用，不进插件的共享清单。Perses 0.55 自带的 react-query v4、MUI 6 与 emotion 只在本包内。
// - 面板与查询插件静态打包（dynamicImportPluginLoader），不经 Perses 的远程插件加载。
// - 数据源由平台注入：看板只引用逻辑名 metrics，datasourceApi 把它解析到同源的可观测访问代理（原型里是模拟接口）。
import { ThemeProvider } from '@mui/material';
import type { DashboardResource, DatasourceApi, DatasourceResource, GlobalDatasourceResource } from '@perses-dev/client';
import { ChartsProvider, generateChartsTheme, getTheme, SnackbarProvider } from '@perses-dev/components';
import { HotkeysProvider, PanelFocusProvider, ViewDashboard } from '@perses-dev/dashboards';
import { getPluginModule as prometheusModule } from '@perses-dev/prometheus-plugin';
import { dynamicImportPluginLoader, PluginRegistry } from '@perses-dev/plugin-system';
import { getPluginModule as timeseriesModule } from '@perses-dev/timeseries-chart-plugin';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { useMemo, useState } from 'react';
import { QueryParamProvider } from 'use-query-params';
import { WindowHistoryAdapter } from 'use-query-params/adapters/window';

const pluginLoader = dynamicImportPluginLoader([
  { resource: prometheusModule(), importPlugin: () => import('@perses-dev/prometheus-plugin') },
  { resource: timeseriesModule(), importPlugin: () => import('@perses-dev/timeseries-chart-plugin') },
]);

function demoDashboard(): DashboardResource {
  const now = new Date().toISOString();
  return {
    kind: 'Dashboard',
    metadata: { name: 'spike-demo', project: 'spike', createdAt: now, updatedAt: now, version: 0 },
    spec: {
      display: { name: 'Spike demo' },
      duration: '1h',
      variables: [],
      panels: {
        cpu: {
          kind: 'Panel',
          spec: {
            display: { name: 'CPU usage' },
            plugin: { kind: 'TimeSeriesChart', spec: {} },
            queries: [
              {
                kind: 'TimeSeriesQuery',
                spec: {
                  plugin: {
                    kind: 'PrometheusTimeSeriesQuery',
                    spec: { query: 'rate(cpu_seconds_total[5m])', datasource: { kind: 'PrometheusDatasource', name: 'metrics' } },
                  },
                },
              },
            ],
          },
        },
      },
      layouts: [
        {
          kind: 'Grid',
          spec: { items: [{ x: 0, y: 0, width: 24, height: 8, content: { $ref: '#/spec/panels/cpu' } }] },
        },
      ],
    },
  } as unknown as DashboardResource;
}

function platformDatasources(prometheusUrl: string): DatasourceApi {
  const metrics = (project?: string) =>
    ({
      kind: project === undefined ? 'GlobalDatasource' : 'Datasource',
      metadata: { name: 'metrics', ...(project === undefined ? {} : { project }) },
      spec: { default: true, plugin: { kind: 'PrometheusDatasource', spec: { directUrl: prometheusUrl } } },
    }) as unknown as DatasourceResource & GlobalDatasourceResource;
  return {
    getDatasource: (project) => Promise.resolve(metrics(project)),
    getGlobalDatasource: () => Promise.resolve(metrics()),
    listDatasources: (project) => Promise.resolve([metrics(project)]),
    listGlobalDatasources: () => Promise.resolve([metrics()]),
  };
}

export interface PersesDashboardViewProps {
  /** 可观测访问代理的同源地址。 */
  prometheusUrl: string;
  dark?: boolean;
}

export function PersesDashboardView({ prometheusUrl, dark = false }: PersesDashboardViewProps) {
  const [queryClient] = useState(() => new QueryClient({ defaultOptions: { queries: { refetchOnWindowFocus: false, retry: false } } }));
  const muiTheme = useMemo(() => getTheme(dark ? 'dark' : 'light', undefined, true), [dark]);
  const chartsTheme = useMemo(() => generateChartsTheme(muiTheme, {}), [muiTheme]);
  const dashboard = useMemo(demoDashboard, []);
  const datasourceApi = useMemo(() => platformDatasources(prometheusUrl), [prometheusUrl]);
  return (
    <ThemeProvider theme={muiTheme}>
      <ChartsProvider chartsTheme={chartsTheme}>
        <QueryParamProvider adapter={WindowHistoryAdapter}>
          <QueryClientProvider client={queryClient}>
            <SnackbarProvider anchorOrigin={{ vertical: 'bottom', horizontal: 'right' }}>
              <PluginRegistry
                pluginLoader={pluginLoader}
                defaultPluginKinds={{ Panel: 'TimeSeriesChart', TimeSeriesQuery: 'PrometheusTimeSeriesQuery' }}
              >
                <HotkeysProvider>
                  <PanelFocusProvider>
                    <ViewDashboard
                      dashboardResource={dashboard}
                      datasourceApi={datasourceApi}
                      isReadonly
                      isVariableEnabled={false}
                      isAnnotationEnabled={false}
                      isDatasourceEnabled={false}
                      disableShortcuts
                    />
                  </PanelFocusProvider>
                </HotkeysProvider>
              </PluginRegistry>
            </SnackbarProvider>
          </QueryClientProvider>
        </QueryParamProvider>
      </ChartsProvider>
    </ThemeProvider>
  );
}
