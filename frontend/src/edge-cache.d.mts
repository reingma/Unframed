export const EDGE_CACHE_CONTROL: string;

export function edgeCacheControl(
  method: string | undefined,
  url: string | undefined,
  status: number,
  current: number | string | string[] | undefined,
): number | string | string[] | undefined;

export function keepFromEdge(): void;
