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
export function recoverPage(home?: boolean): void;
export function guardedNavigation(proceed: () => void, documentNavigation?: boolean): boolean;
export function useNavigationProtection(): Protection | null;
export function useNavigationGuard(guard: Guard): void;
export function useNavigationGuardRegistration(): (guard: Guard | null) => void;
export function useApplicationNavigation(
  scope: string,
  ownsPath: (pathname: string) => boolean,
): { path: string; navigate: (target: string) => void };

export type WorkshopRoute = {
  page: string;
  projectId?: string;
  documentId?: string;
};
type WorkshopPaths<Route extends WorkshopRoute> = {
  matchPath: (pathname: string) => Route | undefined;
  pathFor: (page: string, projectId?: string, documentId?: string) => string | undefined;
};

type WorkshopIdentity = { id: string; path: string };

/** Check host modules with satisfies, retaining exact page loaders and routes. */
export type WorkshopModule<Definition extends WorkshopIdentity & { icon: unknown }> =
  WorkshopPaths<WorkshopRoute> & {
    definition: Definition;
    supportsProjects: boolean;
    shell: Definition["id"];
    shellConfig: {
      className?: string;
      brandClassName?: string;
      subtitle: string;
      backSubtitle: string;
      navigation: readonly {
        page: string;
        label: string;
        icon: Definition["icon"];
        activePages: readonly string[];
      }[];
    };
    pages: Readonly<Record<string, () => Promise<{ default: unknown }>>>;
  };

export function useWorkshopNavigation<Route extends WorkshopRoute>(
  module: WorkshopPaths<Route> & { definition: WorkshopIdentity },
  appsPath?: string,
): {
  route: (Route & WorkshopRoute) | undefined;
  navigate: (page: string, projectId?: string, documentId?: string) => void;
  go: (target: string) => void;
};
