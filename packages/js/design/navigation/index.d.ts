import type { Context, ReactElement, ReactNode } from "react";

/** Return true to defer navigation. Call resume once after approval. */
export type Guard = (resume: () => void) => boolean;
export type Protection = {
  register: (guard: Guard) => () => void;
  protect: (proceed: () => void, documentNavigation?: boolean) => boolean;
  allowsUnload: () => boolean;
};
export const NAVIGATION_COMMITTED: "future-props:navigation-committed";
export const ProtectionContext: Context<Protection | null>;
export function NavigationProtection(props: { children: ReactNode }): ReactElement;
export function guardedNavigation(proceed: () => void, documentNavigation?: boolean): boolean;
export function useNavigationProtection(): Protection | null;
export function useNavigationGuard(guard: Guard): void;
export function useNavigationGuardRegistration(): (guard: Guard | null) => void;
export function useApplicationNavigation(
  scope: string,
  ownsPath: (pathname: string) => boolean,
): { path: string; navigate: (target: string) => void };
