// Serves the issuer's two discovery paths, its token endpoint and its browser
// endpoints from the API (see docs/DEPLOYMENT.md, "Discovery document"). Routed
// only at those exact paths of the issuer's host; every other request to the issuer never
// reaches this Worker.
//
// The token endpoint discovery names is the API's. A client that puts
// /oauth2/token behind the issuer instead of reading discovery gets the same
// one here, not the authorization server's own, which knows neither the grants
// nor the defaults the API adds.
//
// The browser endpoints (authorization, device verification, sign-out) go to the
// API, which gives a browser one session per tenant and asks the authorization
// server itself (dev-docs/tenant-sessions.md). The cookies stay the issuer's.
//
// Discovery: when the API does not answer with a document for this issuer, the request
// goes on to the issuer's origin — the authorization server's own document,
// which clients read before this Worker existed.

const PATHS = new Set([
  '/.well-known/openid-configuration',
  '/.well-known/oauth-authorization-server',
]);

const TO_API = new Set([
  '/oauth2/token',
  '/oauth2/auth',
  '/oauth2/device/verify',
  '/oauth2/sessions/logout',
]);

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (TO_API.has(url.pathname)) {
      // As it came: method, headers, body, and the API's answer whatever it is.
      return fetch(new Request(new URL(url.pathname + url.search, env.API_ORIGIN), request), { redirect: 'manual' });
    }
    if (!PATHS.has(url.pathname) || request.method !== 'GET') {
      return fetch(request);
    }

    // The API answers CORS from the request's Origin; a page reading
    // discovery from another origin needs it passed on.
    const headers = { Accept: 'application/json', 'User-Agent': 'authway-discovery' };
    const origin = request.headers.get('Origin');
    if (origin) {
      headers.Origin = origin;
    }

    try {
      const response = await fetch(new URL(url.pathname, env.API_ORIGIN), { headers });
      if (response.ok) {
        const body = await response.text();
        // A client rejects a document whose issuer is not the address it
        // read it from (OpenID Connect Discovery 1.0 §4.3).
        if (JSON.parse(body).issuer === url.origin) {
          return new Response(body, response);
        }
      }
    } catch {
      // fall through to the issuer's origin
    }
    return fetch(request);
  },
};
