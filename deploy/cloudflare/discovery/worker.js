// Serves the issuer's two discovery paths and its token endpoint from the API
// (see docs/DEPLOYMENT.md, "Discovery document"). Routed only at those three
// exact paths of the issuer's host; every other request to the issuer never
// reaches this Worker.
//
// The token endpoint discovery names is the API's. A client that puts
// /oauth2/token behind the issuer instead of reading discovery gets the same
// one here, not the authorization server's own, which knows neither the grants
// nor the defaults the API adds.
//
// Discovery: when the API does not answer with a document for this issuer, the request
// goes on to the issuer's origin — the authorization server's own document,
// which clients read before this Worker existed.

const PATHS = new Set([
  '/.well-known/openid-configuration',
  '/.well-known/oauth-authorization-server',
]);

const TOKEN_PATH = '/oauth2/token';

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (url.pathname === TOKEN_PATH) {
      // As it came: method, headers, body, and the API's answer whatever it is.
      return fetch(new Request(new URL(TOKEN_PATH + url.search, env.API_ORIGIN), request), { redirect: 'manual' });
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
