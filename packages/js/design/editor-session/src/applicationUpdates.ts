const channels = new Map<string, BroadcastChannel>();
const dataEvent = "fpl:application-data-changed";
function dataChannel(application: string) {
  if (
    typeof window === "undefined" ||
    typeof document === "undefined" ||
    typeof BroadcastChannel === "undefined"
  )
    return;
  let channel = channels.get(application);
  if (!channel) {
    channel = new BroadcastChannel(`fpl:data:${application}`);
    channel.onmessage = (event) => {
      if (event.data?.type === "data-changed")
        window.dispatchEvent(
          new CustomEvent(dataEvent, { detail: { application } }),
        );
    };
    channels.set(application, channel);
  }
  return channel;
}
/** No account, prompt, resource or document content crosses this channel. Refresh still authenticates. */
export function announceApplicationDataChange(application: string | undefined) {
  if (application)
    dataChannel(application)?.postMessage({ type: "data-changed" });
}
export function subscribeApplicationData(
  application: string,
  changed: () => void,
) {
  dataChannel(application);
  const listener = (event: Event) => {
    if ((event as CustomEvent).detail?.application === application) changed();
  };
  window.addEventListener(dataEvent, listener);
  return () => window.removeEventListener(dataEvent, listener);
}
export function readApplicationVersion(html: string) {
  const attribute = (name: string) =>
    html.match(
      new RegExp(
        `<meta\\s+name=["']fpl-application-${name}["']\\s+content=["']([^"']+)["']\\s*/?>`,
      ),
    )?.[1] ?? "";
  return { application: attribute("id"), build: attribute("build") };
}
export function observeApplicationVersion(options: {
  application: string;
  loaded: { application: string; build: string };
  fetchHtml: () => Promise<string>;
  changed: () => void;
  interval?: number;
  target?: Pick<Window, "addEventListener" | "removeEventListener">;
}) {
  let active = true,
    busy = false;
  const check = async () => {
    if (
      !active ||
      busy ||
      !options.loaded.build ||
      options.loaded.application !== options.application
    )
      return;
    busy = true;
    try {
      const current = readApplicationVersion(await options.fetchHtml());
      if (
        active &&
        current.application === options.application &&
        current.build &&
        current.build !== options.loaded.build
      )
        options.changed();
    } catch {
      /* Disconnection does not imply a new release. */
    } finally {
      busy = false;
    }
  };
  const target = options.target ?? window;
  const focus = () => void check();
  target.addEventListener("focus", focus);
  const timer = setInterval(focus, options.interval ?? 30000);
  void check();
  return () => {
    active = false;
    clearInterval(timer);
    target.removeEventListener("focus", focus);
  };
}
export function currentApplicationVersion() {
  return {
    application:
      typeof document === "undefined"
        ? ""
        : (document.querySelector<HTMLMetaElement>(
            'meta[name="fpl-application-id"]',
          )?.content ?? ""),
    build:
      typeof document === "undefined"
        ? ""
        : (document.querySelector<HTMLMetaElement>(
            'meta[name="fpl-application-build"]',
          )?.content ?? ""),
  };
}
export function addApplicationBuild(request: Request) {
  const current = currentApplicationVersion();
  if (current.application && current.build) {
    request.headers.set("X-Application-Id", current.application);
    request.headers.set("X-Application-Build", current.build);
  }
  return request;
}
export function observeApplicationBuild(response: Response) {
  const current = currentApplicationVersion(),
    build = response.headers.get("X-Application-Build");
  if (
    current.application &&
    current.build &&
    response.headers.get("X-Application-Id") === current.application &&
    build &&
    build !== current.build
  )
    window.dispatchEvent(
      new CustomEvent("future-props:application-update", {
        detail: {
          service: current.application,
          required: response.headers.get("X-Application-Update") === "required",
        },
      }),
    );
}
