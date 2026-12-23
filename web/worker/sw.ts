// Shows a page of its own when the instance cannot be reached. It keeps only
// the files of that page. Everything else goes to the network untouched, so
// nothing of a space can ever get into this store, and an update of the
// program needs no care: its files always come from the program.

const worker = self as unknown as ServiceWorkerGlobalScope;

const store = "unreachable";
const kept = ["/unreachable.html", "/unreachable.css", "/js/reload.js?kept"];
/** A computer that sleeps does not refuse a connection, it stays silent. */
const patience = 10_000;

/** All files or none, so that they fit together. */
async function renew(): Promise<void> {
  const cache = await caches.open(store);
  await cache.addAll(kept.map((path) => new Request(path, { cache: "no-cache" })));
}

/** The page from the program, or nothing if only a proxy answers, or nobody. */
async function reach(request: Request): Promise<Response | undefined> {
  // Ends the request, because the browser lets the next one wait for it.
  const patient = new AbortController();
  const timer = setTimeout(() => patient.abort(), patience);
  const answer = await fetch(request, { signal: patient.signal }).catch(() => undefined);
  clearTimeout(timer);
  return answer && ![502, 503, 504].includes(answer.status) ? answer : undefined;
}

worker.addEventListener("install", (event) => {
  event.waitUntil(renew().then(() => worker.skipWaiting()));
});

worker.addEventListener("activate", (event) => {
  event.waitUntil(worker.clients.claim());
});

worker.addEventListener("fetch", (event) => {
  const { request } = event;
  const { origin, pathname, search } = new URL(request.url);
  if (request.mode === "navigate" && request.method === "GET") {
    const reached = reach(request);
    event.respondWith(
      reached.then(async (page) => page ?? (await caches.match("/unreachable.html")) ?? Response.error()),
    );
    // The program may be another version by now.
    event.waitUntil(reached.then((page) => page && renew()).catch(() => undefined));
  } else if (origin === location.origin && kept.includes(pathname + search)) {
    event.respondWith(caches.match(request).then((file) => file ?? fetch(request)));
  }
});
