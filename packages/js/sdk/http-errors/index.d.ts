export type ProblemDetail = { code?: string; detail?: unknown; status?: number; current?: unknown; log_id?: string; [key: string]: unknown };
export function parseProblemDetail(value: unknown): ProblemDetail;
export function problemDetailMessage(problem: ProblemDetail, fallback?: string): string;
export class ApiError extends Error { readonly problem: ProblemDetail; readonly status: number; constructor(message: string, problem: ProblemDetail, status: number); }
export function apiErrorMessage(error: unknown, fallback?: string): string;
