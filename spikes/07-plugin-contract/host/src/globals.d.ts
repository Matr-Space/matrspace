/// <reference types="@rsbuild/core/types" />

interface SpikeHostInfo {
  react: unknown;
  sdkInstanceId: string;
  uiInstanceId: string;
  plugins: string[];
  failures: { name: string; reason: string }[];
  rejectedMessageKeys: string[];
  tailwind: string;
  ready: boolean;
}

interface Window {
  __SPIKE_HOST__?: SpikeHostInfo;
  __SPIKE_PLUGINS__?: Record<string, { react: unknown; sdkInstanceId: string; uiInstanceId: string }>;
}
