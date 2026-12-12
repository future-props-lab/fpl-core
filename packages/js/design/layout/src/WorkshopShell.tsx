import { ResponsiveImage } from "./ResponsiveImage";
import {
  ResponsiveSidebarPanel,
  ResponsiveSidebarProvider,
} from "./ResponsiveSidebar";
import type {
  ReactNode,
  ElementType,
  ComponentType,
  ImgHTMLAttributes,
} from "react";
export type WorkshopShellModule = {
  definition: {
    id: string;
    name: string;
    icon: ElementType;
    brandImage?: string;
  };
  shellConfig: {
    className?: string;
    subtitle: string;
    brandClassName?: string;
    backSubtitle?: string;
    navigation: readonly {
      page: string;
      label: string;
      icon: ElementType;
      activePages: readonly string[];
    }[];
  };
};
import { WorkshopSidebar, WorkshopNavigation } from "./WorkshopSidebar";

export function WorkshopShell({
  module,
  BrandImage,
  page,
  navigate,
  onBack,
  children,
}: {
  module: WorkshopShellModule;
  BrandImage?: ComponentType<ImgHTMLAttributes<HTMLImageElement>>;
  page: string;
  navigate: (page: string) => void;
  onBack: () => void;
  children: ReactNode;
}) {
  const { definition, shellConfig } = module;
  const BrandIcon = definition.icon;
  return (
    <ResponsiveSidebarProvider
      label={`${definition.name}导航`}
      routeKey={page}
      collapsible
      storageKey={`future-props-sidebar-${definition.id}-collapsed`}
    >
      <div
        className={["workshop-shell", shellConfig.className]
          .filter(Boolean)
          .join(" ")}
      >
        <ResponsiveSidebarPanel>
          <WorkshopSidebar
            name={definition.name}
            subtitle={shellConfig.subtitle}
            brandClassName={shellConfig.brandClassName}
            brand={
              definition.brandImage ? (
                <ResponsiveImage
                  image={BrandImage}
                  src={definition.brandImage}
                  fallback={<BrandIcon aria-hidden />}
                  width={34}
                  height={34}
                  alt=""
                  aria-hidden
                  draggable={false}
                />
              ) : (
                <BrandIcon aria-hidden />
              )
            }
            backSubtitle={shellConfig.backSubtitle}
            onBack={onBack}
          >
            <WorkshopNavigation
              label={`${definition.name}导航`}
              items={shellConfig.navigation.map((item) => ({
                id: item.page,
                label: item.label,
                icon: <item.icon aria-hidden />,
                active: item.activePages.includes(page),
                onSelect: () => navigate(item.page),
              }))}
            />
          </WorkshopSidebar>
        </ResponsiveSidebarPanel>
        <main className="workshop-main">{children}</main>
      </div>
    </ResponsiveSidebarProvider>
  );
}
