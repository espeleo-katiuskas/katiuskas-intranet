// The page's side of working with no connection (the other side is the service worker, /sw.js): it
// registers it, keeps the list of places and its catalogues fresh in the copy that the worker has, says
// when the page is a copy or the intranet stops answering, sends what the person did with no connection (the outbox, js/outbox.js) when
// there is one, and forgets the copies when the person signs out.
import { flush } from './outbox.js';

// The cache where the worker keeps the data: the same name as in sw.js.
const DATA_CACHE = 'katiuskas-data';
const REFRESH_KEY = 'katiuskas:offline-refresh';
// The list of places is kept up to date at most this often, whatever pages are opened.
const REFRESH_EVERY_MS = 6 * 60 * 60 * 1000;
// What the page of the places and the page of one place need besides the places themselves, the
// holidays that the calendar of the activities marks and the data of interest of the home page.
const PRELOAD = [
  '/places',
  '/places/types',
  '/places/subtypes',
  '/places/geologies',
  '/systems',
  '/holidays',
  '/club-info',
];
// The first page of the activities that are still active, as the page of the activities asks for it (it
// has to be the very same question to be answered from the copy).
const ACTIVE_ACTIVITIES = `/activities?${new URLSearchParams({ limit: '50', offset: '0', order: 'asc', active: 'true' })}`;
// Of how many of them, the nearest, what their pages show is kept ahead of time: they are the ones that
// somebody is about to go to.
const PRELOAD_ACTIVITIES = 10;
// Whether the intranet answers is asked to its health check (which the worker leaves alone and the
// statistics do not count): now and then while all is well, more often while it does not answer.
const HEALTH_URL = '/api/v1/health';
const CHECK_EVERY_MS = 60 * 1000;
const RETRY_EVERY_MS = 20 * 1000;
const CHECK_TIMEOUT_MS = 4000;

function supported() {
  return 'serviceWorker' in navigator && window.isSecureContext;
}

// Waits for the worker to be the one that answers this page's requests: on the very first visit it is
// only installed after the page started, and takes over a moment later.
async function waitForWorker() {
  await navigator.serviceWorker.ready;
  if (navigator.serviceWorker.controller) return true;
  return new Promise((resolve) => {
    const done = (value) => () => resolve(value);
    navigator.serviceWorker.addEventListener('controllerchange', done(true), { once: true });
    setTimeout(done(false), 5000);
  });
}

// Asks for the list of places and what goes with it, through the worker, which keeps the answers. Not more
// than once in a few hours; and nothing if the page itself is a copy.
async function refreshPlaces(apiFetch) {
  try {
    const last = Number(localStorage.getItem(REFRESH_KEY)) || 0;
    if (Date.now() - last < REFRESH_EVERY_MS) return;
    if (!(await waitForWorker())) return;
    const answers = await Promise.all([
      ...PRELOAD.map((path) => apiFetch(path)),
      apiFetch(ACTIVE_ACTIVITIES),
    ]);
    const active = answers[answers.length - 1];
    // What each of the next activities shows, one activity at a time so as not to ask for much at once.
    for (const activity of active.slice(0, PRELOAD_ACTIVITIES)) {
      await Promise.allSettled(
        ['', '/participants', '/places', '/guests', '/resources'].map((part) =>
          apiFetch(`/activities/${activity.id}${part}`),
        ),
      );
    }
    // The files kept by the worker are looked at again too, since a deployment changes them.
    navigator.serviceWorker.controller?.postMessage('refresh-files');
    localStorage.setItem(REFRESH_KEY, String(Date.now()));
  } catch {
    // Without connection, or refused: it is tried again with the next page.
  }
}

// Sends what is waiting in the outbox for this person, and tells `onSent` which entries went.
async function sendOutbox(api, login, onSent) {
  try {
    const sent = await flush(login, api);
    if (sent.length) onSent(sent);
  } catch {
    // Without connection or storage: it is tried again with the next page, or when the connection is back.
  }
}

// Called by every page once the session is known. `api` is { apiFetch, apiFetchForm } of api.js; `offline`
// says the session could not be checked and the page runs on what is kept; `login` is the person and
// `onSent` is called with the entries of the outbox that have just been sent.
export function initOffline(api, { offline, login, onSent }) {
  const send = () => sendOutbox(api, login, onSent);
  // What was left in the outbox goes now. A page that is a copy is loaded again when the intranet
  // answers, and so sends it then.
  if (!offline) setTimeout(send, 1500);
  if (!supported()) {
    if (!offline) window.addEventListener('online', send);
    return;
  }
  watchConnection({ copy: offline, onBack: send });
  navigator.serviceWorker.register('/sw.js').catch(() => {});
  // After the page has had its own requests, not before: it is a favour to nobody.
  if (!offline) setTimeout(() => refreshPlaces(api.apiFetch), 2000);
}

async function intranetAnswers() {
  try {
    const response = await fetch(HEALTH_URL, {
      cache: 'no-store',
      signal: AbortSignal.timeout(CHECK_TIMEOUT_MS),
    });
    return response.ok;
  } catch {
    return false;
  }
}

function renderOfflineNotice(text) {
  const notice = document.createElement('div');
  notice.className = 'offline-notice';
  notice.setAttribute('role', 'status');
  notice.textContent = text;
  document.body.prepend(notice);
  return notice;
}

// Shows the strip while the intranet does not answer and takes it away when it does. The browser's
// `online` and `offline` events only tell about the network of the device, so it is also asked: from
// time to time while the tab is in sight, on coming back to it and when a request of the page fails.
// A page that is a `copy` is loaded again once there is an answer, with everything on line; any other
// stays as it is and `onBack` is called.
function watchConnection({ copy, onBack }) {
  let notice = copy
    ? renderOfflineNotice(
        'Sin conexión: se ven los datos guardados en este dispositivo. Tus ediciones se envían al volver.',
      )
    : null;
  let timer = null;
  let checking = false;

  const lost = () => {
    notice ??= renderOfflineNotice(
      'Sin conexión con la intranet. Tus ediciones se envían al volver.',
    );
    schedule();
  };
  const back = () => {
    if (copy) {
      // Loading again would lose what is being typed in a dialog: it waits until it is closed.
      if (!document.querySelector('dialog[open]')) window.location.reload();
      return;
    }
    if (!notice) return;
    notice.remove();
    notice = null;
    onBack();
  };
  const check = async () => {
    if (checking || document.hidden) return;
    checking = true;
    if (await intranetAnswers()) back();
    else lost();
    checking = false;
    schedule();
  };
  function schedule() {
    clearTimeout(timer);
    timer = setTimeout(
      () => {
        // A hidden tab asks nothing: it does when it is looked at again.
        if (document.hidden) schedule();
        else check();
      },
      notice ? RETRY_EVERY_MS : CHECK_EVERY_MS,
    );
  }

  window.addEventListener('offline', lost);
  window.addEventListener('online', () => {
    // What waits in the outbox goes even if the strip never showed up.
    if (!copy && !notice) onBack();
    check();
  });
  window.addEventListener('katiuskas:network-error', check);
  document.addEventListener('visibilitychange', check);
  schedule();
}

// Forgets the copies of the data (they are of the person who signs out).
export async function clearOfflineData() {
  try {
    localStorage.removeItem(REFRESH_KEY);
    if ('caches' in window) await caches.delete(DATA_CACHE);
  } catch {
    // Nothing to forget, or it cannot be done: the next person to sign in refreshes them anyway.
  }
}
