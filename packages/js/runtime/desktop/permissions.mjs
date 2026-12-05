/** Allow native fullscreen only for the application's own pages. */
export function configureDesktopPermissions(session, origin) {
  const allows = (contents, permission, requestingUrl) => {
    if (permission !== 'fullscreen' || !contents) return false;
    try {
      return new URL(contents.getURL()).origin === origin
        && new URL(requestingUrl).origin === origin;
    } catch { return false; }
  };
  session.setPermissionRequestHandler((contents, permission, callback, details) => {
    callback(allows(contents, permission, details?.requestingUrl));
  });
  session.setPermissionCheckHandler((contents, permission, requestingOrigin) =>
    allows(contents, permission, requestingOrigin));
}
