// Serves the console under /console/ of another host — an organization's own
// login domain — from the console's site (see docs/DEPLOYMENT.md, "The console
// at a second address"). Routed only at /console and /console/* of that host;
// everything else there never reaches this Worker.
//
// The console's site carries a build for that path at /console/. The console
// is a static page that calls the API itself: nothing a person sends passes
// through here, so only GET and HEAD are answered, and no cookie is passed on.

const BASE = '/console/';

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (request.method !== 'GET' && request.method !== 'HEAD') {
      return new Response(null, { status: 405, headers: { Allow: 'GET, HEAD' } });
    }
    if (!url.pathname.startsWith(BASE)) {
      return Response.redirect(url.origin + BASE + url.search, 308);
    }

    // A file is asked for by its name; any other path is a page of the
    // console, which its router finds in the address.
    const isFile = /\.[^/]+$/.test(url.pathname);
    const site = await fetch(new URL(isFile ? url.pathname : BASE, env.CONSOLE_ORIGIN), {
      method: request.method,
      headers: { 'User-Agent': 'authway-console' },
      redirect: 'follow',
    });

    const response = new Response(site.body, site);
    // The site answers a file it does not have with its start page.
    if (isFile && (response.headers.get('Content-Type') ?? '').startsWith('text/html')) {
      return new Response('Not found', { status: 404 });
    }
    response.headers.delete('Set-Cookie');
    response.headers.set('Content-Security-Policy', "frame-ancestors 'none'");
    response.headers.set('X-Content-Type-Options', 'nosniff');
    response.headers.set('Referrer-Policy', 'same-origin');
    if (!isFile) response.headers.set('Cache-Control', 'no-cache');
    return response;
  },
};
