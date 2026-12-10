import {coreCsrfToken} from '@platform/embedded';
export function applySessionHeaders(request:Request){const token=coreCsrfToken();if(token&&!['GET','HEAD'].includes(request.method))request.headers.set('X-CSRF-Token',token);return request;}
export function notifyAuthRequired(){window.dispatchEvent(new Event('fpl:auth-required'));}
export const getCsrfToken=coreCsrfToken;
