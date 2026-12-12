import type { ReactNode, ComponentType, ImgHTMLAttributes, ElementType, ReactElement, Ref, Context } from "react";
export type WorkshopShellModule = {
 definition: {id:string;name:string;icon:ElementType;brandImage?:string};
 shellConfig: {className?:string;subtitle:string;brandClassName?:string;backSubtitle?:string;
 navigation:readonly {page:string;label:string;icon:ElementType;activePages:readonly string[]}[]};
};
export function WorkshopShell(props:{module:WorkshopShellModule;BrandImage?:ComponentType<ImgHTMLAttributes<HTMLImageElement>>;page:string;navigate:(page:string)=>void;onBack:()=>void;children:ReactNode}):ReactElement;
export type SidebarLayoutContextValue = {collapsed:boolean;railCompact:boolean;narrow:boolean;collapsible:boolean;label:string;expand:()=>void;toggleCollapsed:()=>void};
export const SidebarLayoutContext:Context<SidebarLayoutContextValue|null>;
export function useSidebarLayout():SidebarLayoutContextValue|null;
export function SidebarCollapseToggle():ReactElement|null;
export type ResponsiveSidebarProps = {children:ReactNode;label:string;routeKey:string;collapsible?:boolean;storageKey?:string;defaultCollapsed?:boolean;onCollapseChange?:(collapsed:boolean)=>void};
export function ResponsiveSidebarProvider(props:ResponsiveSidebarProps):ReactElement;
export function ResponsiveSidebarPanel(props:{children:ReactNode}):ReactElement;
export function ResponsiveSidebar(props:ResponsiveSidebarProps):ReactElement;
export function WorkshopSidebar(props:{name:string;subtitle:string;brand:ReactNode;brandClassName?:string;backSubtitle?:string;onBack?:()=>void;children:ReactNode;className?:string;sidebarRef?:((node:HTMLElement|null)=>void|(()=>void))|{current:HTMLElement|null}|null;label?:string;brandAction?:ReactNode;footer?:ReactNode}):ReactElement;
export function WorkshopNavigation(props:{label:string;items:{id:string;label:string;icon:ReactNode;active?:boolean;onSelect:()=>void}[]}):ReactElement;
