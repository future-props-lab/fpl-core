export const modelQueryKeys = {
  catalog: ["model-catalog"] as const,
  categories: ["model-categories"] as const,
  logs: ["model-logs"] as const,
  logList: (filters: unknown) => ["model-logs", filters] as const,
  log: (id: string) => ["model-log", id] as const,
  logStats: ["model-log-stats"] as const,
};
