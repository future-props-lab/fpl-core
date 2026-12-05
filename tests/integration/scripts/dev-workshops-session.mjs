/** Trusted launcher handoff into the development desktop's own cookie jar. */
export function desktopCookieDetails(headers, origin, now = Date.now() / 1000) {
  return headers.map(header => {
    const [pair, ...attributes] = header.split(';');
    const equals = pair.indexOf('=');
    if (equals < 1) throw Error('开发会话 Cookie 无效');
    const fields = new Map(attributes.map(value => {
      const [name, ...parts] = value.trim().split('=');
      return [name.toLowerCase(), parts.join('=')];
    }));
    const maxAge = Number(fields.get('max-age'));
    if (!Number.isFinite(maxAge) || maxAge <= 0) throw Error('开发会话期限无效');
    return {url:origin, name:pair.slice(0, equals), value:pair.slice(equals + 1),
      path:'/', httpOnly:fields.has('httponly'), sameSite:'strict', expirationDate:now + maxAge};
  });
}

export async function installDesktopSession({session, origin, headers, readIdentity}) {
  const details = desktopCookieDetails(headers, origin);
  const names = new Set(details.map(cookie => cookie.name));
  const existing = (await session.cookies.get({url:origin})).filter(cookie => names.has(cookie.name));
  if (existing.some(cookie => cookie.httpOnly)) {
    const [current, launched] = await Promise.all([
      readIdentity(existing.map(cookie => cookie.name + '=' + cookie.value).join('; ')),
      readIdentity(details.map(cookie => cookie.name + '=' + cookie.value).join('; ')),
    ]);
    if (!launched) throw Error('开发启动会话已失效');
    // Keep a manually selected, valid account instead of switching to the owner.
    if (current && current !== launched) return false;
  }
  for (const cookie of details) await session.cookies.set(cookie);
  return true;
}
