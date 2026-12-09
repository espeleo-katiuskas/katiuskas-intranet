import {
  apiFetch,
  escapeHtml,
  hasAnyRole,
  isOffline,
  normalizeForSearch,
  showError,
  showFeedback,
} from './api.js';
import { initAreasManager } from './areas-manager.js';
import { distanceM, formatDistance } from './bearing.js';
import {
  bindPlaceInfo,
  createMap,
  mapLegend,
  offerOnMapClick,
  placeMarker,
  userPosition,
} from './map-common.js';
import { initPage } from './layout.js';
import { createOsmLayer } from './osm-layer.js';
import { initModal, openModal } from './modal.js';
import { openChooseArea } from './place-choose-area.js';
import { openPlaceDialog } from './place-dialog.js';
import { bindPendingList } from './pending-list.js';
import { overlayList, pendingEntries } from './pending-overlay.js';
import { initSortableHeaders } from './sortable-headers.js';
import {
  loadGeologies,
  loadSubtypes,
  loadSystems,
  loadTypes,
  placeTypeLabel,
  STATE_LABELS,
  stateBadge,
} from './places-common.js';

const user = await initPage();
const isAdmin = hasAnyRole(user, ['admin']);

// With no connection the list of places is for looking and for "+ Nuevo lugar"; the systems, the zones and
// the catalogues need the API.
if (isOffline()) {
  for (const id of ['systems-link', 'manage-areas', 'manage-types']) {
    document.getElementById(id).hidden = true;
  }
}

const tableBody = document.getElementById('places-table-body');
const searchInput = document.getElementById('places-search');
const typeFilter = document.getElementById('type-filter');
const stateFilter = document.getElementById('state-filter');
const subtypeFilter = document.getElementById('subtype-filter');
const countLine = document.getElementById('places-count');
// The map of the list is the only one with the box to search a place by name.
const WITH_SEARCH = { search: true };
let allPlaces = [];
let types = [];
let subtypes = [];
let systems = [];
let geologies = [];

stateFilter.innerHTML += Object.entries(STATE_LABELS)
  .map(([value, label]) => `<option value="${value}">${label}</option>`)
  .join('');

// What the search looks in: what a row shows (the zone it is in, and so its province, its community and
// its country too, and the geology of a cave), and the other names of the place.
function searchText(place) {
  return normalizeForSearch(
    [
      place.name,
      ...place.alt_names,
      place.type_name,
      place.subtype,
      place.geology,
      STATE_LABELS[place.state],
      place.area_names,
    ]
      .filter(Boolean)
      .join(' '),
  );
}

// A measure in metres, or a dash if the place has none (only a cavity has them).
function metres(value) {
  return value == null ? '—' : `${value} m`;
}

// How the table is ordered: by name, A first, to begin with; the columns that are numbers start with the
// greatest. A place with no value in a numeric column (a canyon has no depth) goes last either way.
const sort = { key: 'name', desc: false };
// Where the person is, when the browser says (null until it does): the column "Distancia" is only there
// then, and it starts with the nearest.
let position = null;
const NUMBER_OF = {
  distance: (place) =>
    position ? distanceM(position.lat, position.lon, place.lat, place.lon) : null,
  depth: (place) => place.depth_m,
  length: (place) => place.horizontal_length_m,
  activities: (place) => place.activity_count,
};

function compareBy(key, desc) {
  const byName = (a, b) => a.name.localeCompare(b.name, 'es') || a.id - b.id;
  const number = NUMBER_OF[key];
  return (a, b) => {
    if (number) {
      const [x, y] = [number(a), number(b)];
      if (x == null || y == null) return x == null && y == null ? byName(a, b) : x == null ? 1 : -1;
      return (desc ? y - x : x - y) || byName(a, b);
    }
    const field = key === 'where' ? 'where' : 'name';
    const order = a[field].localeCompare(b[field], 'es');
    return (desc ? -order : order) || byName(a, b);
  };
}

function renderPlace(place) {
  return `
    <tr>
      <td>${
        place.pending
          ? `<strong>${escapeHtml(place.name)}</strong> <span class="badge">Pendiente de enviar</span>`
          : `<a href="/lugar?id=${place.id}"><strong>${escapeHtml(place.name)}</strong></a>`
      }${place.osm_changed ? ' <span class="badge osm-diff">OSM ha cambiado</span>' : ''}${
        place.alt_names.length
          ? `<br><span class="subtitle">${escapeHtml(place.alt_names.join(' · '))}</span>`
          : ''
      }</td>
      <td>${escapeHtml(placeTypeLabel(place))}${
        place.geology ? `<br><span class="subtitle">${escapeHtml(place.geology)}</span>` : ''
      }</td>
      <td>${stateBadge(place.state)}</td>
      <td>${escapeHtml(place.where)}</td>
      ${position ? `<td class="nowrap">${formatDistance(NUMBER_OF.distance(place))}</td>` : ''}
      <td class="nowrap">${metres(place.depth_m)}</td>
      <td class="nowrap">${metres(place.horizontal_length_m)}</td>
      <td>${place.activity_count || '—'}</td>
    </tr>`;
}

// ----- the map: the same places the table shows, with the same filters -----

const params = new URLSearchParams(window.location.search);
let mapView = params.get('vista') === 'mapa';
const focusId = Number(params.get('lugar')) || null; // A place to show first, from its own page.
const focusSystem = Number(params.get('sistema')) || null; // A system whose cavities to show first.
let mapState = null; // { L, map, cluster, markers }, once the map has been made.
let mapStarting = null;
let focused = false;
let focusedSystem = false;

// The points of OpenStreetMap: a layer for each category in the selector of layers of the map.
function setUpOsm(L, map, layersControl) {
  createOsmLayer(L, map, {
    note: document.getElementById('osm-note'),
    layersControl,
    // A point of OpenStreetMap becomes a place of the catalogue: the same form as a new place, filled in.
    onUse: (osm) =>
      openPlaceDialog({
        types,
        subtypes,
        systems,
        geologies,
        osm,
        onSaved: (place) => {
          window.location.href = `/lugar?id=${place.id}`;
        },
      }),
  }).refresh();
}

async function startMap() {
  mapStarting ??= createMap(document.getElementById('places-map'), WITH_SEARCH).then(
    ({ L, map, layersControl }) => {
      const cluster = L.markerClusterGroup({ showCoverageOnHover: false, maxClusterRadius: 45 });
      map.addLayer(cluster);
      // A click where there is no place offers to create one there.
      offerOnMapClick(L, map, {
        label: 'Crear un lugar aquí',
        open: (coordinates) =>
          openPlaceDialog({
            types,
            subtypes,
            systems,
            geologies,
            coordinates,
            onSaved: (place) => {
              window.location.href = `/lugar?id=${place.id}`;
            },
          }),
      });
      setUpOsm(L, map, layersControl);
      mapState = { L, map, cluster, markers: new Map() };
      return mapState;
    },
  );
  return mapStarting;
}

// How close the map is brought to the person when it is centred on them (a few kilometres across).
const POSITION_ZOOM = 12;

// Whether the view of the map is already somebody's choice: the person moved or zoomed it, or filtered the
// places (the view follows what is shown). Once it is, the position of the person, which may arrive late (the
// browser asks them first), does not take the map away from where they put it.
let viewSettled = false;

function centreOnPosition(map) {
  map.setView([position.lat, position.lon], POSITION_ZOOM, { animate: false });
}

// `keepView` redraws the markers and leaves the view as it is.
async function renderMap(shown, keepView = false) {
  const note = document.getElementById('map-note');
  let state;
  try {
    state = await startMap();
  } catch (err) {
    mapStarting = null;
    note.textContent = err.message;
    return;
  }
  const { L, map, cluster, markers } = state;
  cluster.clearLayers();
  markers.clear();
  // A place made with no connection has no page to link to yet: it is only in the table.
  for (const place of shown.filter((p) => !p.pending)) {
    const marker = bindPlaceInfo(placeMarker(L, place), place);
    markers.set(place.id, marker);
  }
  cluster.addLayers([...markers.values()]);
  note.textContent = allPlaces.length
    ? `${shown.length} de ${allPlaces.length} lugares en el mapa.`
    : 'Todavía no hay ningún lugar.';
  if (keepView) return;
  const firstView = !focused;
  const target = firstView && focusId ? markers.get(focusId) : null;
  focused = true;
  if (!firstView) viewSettled = true; // A filter changed what is shown, and the view follows it.
  if (firstView) {
    // Anything the person did to the map is theirs, which a position that comes late does not undo.
    const container = map.getContainer();
    for (const type of ['pointerdown', 'wheel', 'keydown']) {
      container.addEventListener(type, () => (viewSettled = true), { once: true, passive: true });
    }
  }
  if (target) {
    // Close enough for it not to be inside a group; the group draws its markers once the view moved.
    map.once('moveend', () => target.openPopup());
    map.setView(target.getLatLng(), 16, { animate: false });
  } else if (firstView && position && !focusSystem) {
    // The map starts where the person is, if the browser says so.
    centreOnPosition(map);
  } else if (shown.length) {
    // From the page of a system the view starts on its cavities; otherwise, on everything shown.
    const ofSystem =
      !focusedSystem && focusSystem ? shown.filter((p) => p.system_id === focusSystem) : [];
    focusedSystem = true;
    map.fitBounds(L.latLngBounds((ofSystem.length ? ofSystem : shown).map((p) => [p.lat, p.lon])), {
      padding: [30, 30],
      maxZoom: 15,
    });
  }
}

function applyView(map) {
  mapView = map;
  document.getElementById('map-view').hidden = !map;
  document.getElementById('list-view').hidden = map;
  document.getElementById('view-list').setAttribute('aria-pressed', String(!map));
  document.getElementById('view-map').setAttribute('aria-pressed', String(map));
}

function showView(map) {
  applyView(map);
  const url = new URL(window.location.href);
  if (map) url.searchParams.set('vista', 'mapa');
  else url.searchParams.delete('vista');
  url.searchParams.delete('lugar');
  url.searchParams.delete('sistema');
  window.history.replaceState(null, '', url);
  if (map) {
    renderPlaces();
    mapState?.map.invalidateSize(); // It was hidden, so it did not know its size.
  }
}

document.getElementById('map-legend').innerHTML = mapLegend();
document.getElementById('view-list').addEventListener('click', () => showView(false));
document.getElementById('view-map').addEventListener('click', () => showView(true));

// The subtype only makes sense for the cavities, and the state only for the types that have one (or
// for all of them): the filter that does not apply is hidden, and forgotten, so that it never filters
// without being seen.
function syncFilters() {
  const type = types.find((t) => t.id === Number(typeFilter.value));
  const showSubtype = type?.kind === 'cave';
  const showState = !type || type.has_state;
  document.getElementById('subtype-filter-field').hidden = !showSubtype;
  document.getElementById('state-filter-field').hidden = !showState;
  if (!showSubtype) subtypeFilter.value = '';
  if (!showState) stateFilter.value = '';
}

function renderPlaces(options = {}) {
  const words = normalizeForSearch(searchInput.value).split(/\s+/).filter(Boolean);
  const shown = allPlaces.filter(
    (place) =>
      (!typeFilter.value || place.type_id === Number(typeFilter.value)) &&
      (!stateFilter.value || place.state === stateFilter.value) &&
      (!subtypeFilter.value || place.subtype_id === Number(subtypeFilter.value)) &&
      words.every((word) => searchText(place).includes(word)),
  );
  shown.sort(compareBy(sort.key, sort.desc));
  tableBody.innerHTML = shown.length
    ? shown.map(renderPlace).join('')
    : `<tr><td colspan="7">${allPlaces.length ? 'Ningún lugar coincide con la búsqueda.' : 'Todavía no hay ningún lugar.'}</td></tr>`;
  countLine.hidden = allPlaces.length === 0;
  countLine.textContent = `${shown.length} de ${allPlaces.length} lugares`;
  if (mapView) renderMap(shown, options.keepView === true);
}

// The options of a filter, keeping what was chosen if it is still there.
function setOptions(select, all, list) {
  const chosen = select.value;
  select.innerHTML = `<option value="">${all}</option>${list
    .map((item) => `<option value="${item.id}">${escapeHtml(item.name)}</option>`)
    .join('')}`;
  if (list.some((item) => String(item.id) === chosen)) select.value = chosen;
}

// The rows of the table of a catalogue (the types, the geologies): its name to change, how many places
// have it, and the buttons. `fixed` says which items cannot be touched.
function catalogueRows(items, { fixed = () => false, note = () => '', noun }) {
  return items
    .map(
      (item) => `
      <tr>
        <td><div class="field"><input type="text" value="${escapeHtml(item.name)}" data-name="${item.id}" aria-label="Nombre ${noun}"${fixed(item) ? ' disabled' : ''}></div></td>
        <td class="nowrap">${item.place_count}${
          note(item) ? `<br><span class="subtitle">${escapeHtml(note(item))}</span>` : ''
        }</td>
        <td class="nowrap">${
          fixed(item)
            ? '<span class="subtitle">Fijo</span>'
            : `<button type="button" class="btn btn-secondary btn-small" data-save="${item.id}">Guardar</button>
          <button type="button" class="btn btn-danger btn-small" data-delete="${item.id}"${item.place_count ? ' disabled title="Tiene lugares"' : ''}>Borrar</button>`
        }</td>
      </tr>`,
    )
    .join('');
}

function renderCatalogues() {
  document.getElementById('types-table-body').innerHTML = catalogueRows(types, {
    fixed: (t) => t.kind !== 'general',
    note: (t) => (t.has_state ? 'Con estado' : 'Sin estado'),
    noun: 'del tipo',
  });
  document.getElementById('subtypes-table-body').innerHTML = catalogueRows(subtypes, {
    noun: 'del subtipo',
  });
  document.getElementById('geologies-table-body').innerHTML = catalogueRows(geologies, {
    noun: 'de la geología',
  });
}

async function load() {
  try {
    const [places, loadedTypes, loadedSubtypes, loadedSystems, loadedGeologies] = await Promise.all(
      [apiFetch('/places'), loadTypes(), loadSubtypes(), loadSystems(), loadGeologies()],
    );
    // What was done with no connection and is still to be sent shows as if it were done.
    allPlaces = overlayList(places, await pendingEntries(user.login, ['place-edit', 'place-new']), {
      types: loadedTypes,
      subtypes: loadedSubtypes,
      geologies: loadedGeologies,
      systems: loadedSystems,
    });
    types = loadedTypes;
    subtypes = loadedSubtypes;
    systems = loadedSystems;
    geologies = loadedGeologies;
    setOptions(typeFilter, 'Todos', types);
    setOptions(subtypeFilter, 'Todos', subtypes);
    syncFilters();
    if (isAdmin) renderCatalogues();
    renderPlaces();
  } catch (err) {
    tableBody.innerHTML = '<tr><td colspan="5">No se pudieron cargar los lugares.</td></tr>';
    showError(err.message);
  }
}

searchInput.addEventListener('input', renderPlaces);
initSortableHeaders(document.getElementById('places-head'), {
  sort,
  defaultDesc: (key) => key !== 'distance' && key in NUMBER_OF,
  onChange: renderPlaces,
});
typeFilter.addEventListener('change', () => {
  syncFilters();
  renderPlaces();
});
stateFilter.addEventListener('change', renderPlaces);
subtypeFilter.addEventListener('change', renderPlaces);

// Any member can add a place; it goes straight to its page, where the rest is filled in.
document.getElementById('toggle-new-place').addEventListener('click', () => {
  openPlaceDialog({
    types,
    subtypes,
    systems,
    geologies,
    nearby: allPlaces,
    onSaved: (place) => {
      window.location.href = `/lugar?id=${place.id}`;
    },
    onQueued: () => Promise.all([load(), renderPending()]),
  });
});

// The new places made with no connection that wait to be sent (js/outbox.js). One whose zone was not found
// asks the person to choose it.
const renderPending = bindPendingList({
  container: document.getElementById('places-pending'),
  login: user.login,
  matches: (e) => e.kind === 'place-new',
  describe: (e) => `Lugar nuevo: ${e.name}`,
  reload: () => load(),
  actions: (e) =>
    e.needsArea
      ? `<button type="button" class="btn btn-primary btn-small" data-outbox-action="choose-area" data-outbox-id="${e.id}">Elegir zona</button>`
      : '',
  onAction: (name, entry) => {
    if (name === 'choose-area') {
      openChooseArea({ entry, onSent: () => Promise.all([load(), renderPending()]) });
    }
  },
});

// Makes the table of a catalogue and its form work: rename and delete (with a confirmation), and add
// one. After each change everything is loaded again and the dialog stays open. `path` is that of the
// API ("/places/types") and `words` the texts of the messages.
function bindCatalogue({ tbody, form, path, words }) {
  async function change(action, feedback) {
    try {
      await action();
      showFeedback(feedback);
      await load();
    } catch (err) {
      showError(err.message);
    }
  }
  tbody.addEventListener('click', (event) => {
    const save = event.target.closest('button[data-save]');
    if (save) {
      const id = save.dataset.save;
      const name = tbody.querySelector(`input[data-name="${id}"]`).value;
      change(
        () => apiFetch(`${path}/${id}`, { method: 'PUT', body: JSON.stringify({ name }) }),
        words.saved,
      );
      return;
    }
    const del = event.target.closest('button[data-delete]');
    if (del && confirm(words.confirmDelete)) {
      change(() => apiFetch(`${path}/${del.dataset.delete}`, { method: 'DELETE' }), words.deleted);
    }
  });
  form.addEventListener('submit', (event) => {
    event.preventDefault();
    change(async () => {
      await apiFetch(path, {
        method: 'POST',
        body: JSON.stringify({
          name: form.elements.name.value,
          // Only the form of a new type has it: whether its places have a state.
          ...(form.elements.has_state ? { has_state: form.elements.has_state.checked } : {}),
        }),
      });
      form.reset();
    }, words.added);
  });
}

if (isAdmin) {
  initAreasManager(document.getElementById('manage-areas'));
  const dialog = document.getElementById('types-dialog');
  const typeForm = document.getElementById('new-type-form');
  const subtypeForm = document.getElementById('new-subtype-form');
  const geologyForm = document.getElementById('new-geology-form');
  initModal(dialog, typeForm);
  dialog.addEventListener('close', () => {
    subtypeForm.reset();
    geologyForm.reset();
  });
  document.getElementById('manage-types').addEventListener('click', () => openModal(dialog));
  bindCatalogue({
    tbody: document.getElementById('types-table-body'),
    form: typeForm,
    path: '/places/types',
    words: {
      saved: 'Tipo guardado.',
      added: 'Tipo añadido.',
      deleted: 'Tipo borrado.',
      confirmDelete: '¿Borrar este tipo?',
    },
  });
  bindCatalogue({
    tbody: document.getElementById('subtypes-table-body'),
    form: subtypeForm,
    path: '/places/subtypes',
    words: {
      saved: 'Subtipo guardado.',
      added: 'Subtipo añadido.',
      deleted: 'Subtipo borrado.',
      confirmDelete: '¿Borrar este subtipo?',
    },
  });
  bindCatalogue({
    tbody: document.getElementById('geologies-table-body'),
    form: geologyForm,
    path: '/places/geologies',
    words: {
      saved: 'Geología guardada.',
      added: 'Geología añadida.',
      deleted: 'Geología borrada.',
      confirmDelete: '¿Borrar esta geología?',
    },
  });
}

applyView(mapView);
await load();
renderPending();
locate();

// Asks the browser where the person is, once (it is the browser that asks the person, and remembers the
// answer). With a position the list gets its column "Distancia" and can be ordered by it, and the map
// starts on them; with none (no permission, no signal of the GPS, no secure context) it is as it was.
async function locate() {
  const here = await userPosition();
  if (!here) return;
  position = { lat: here.lat, lon: here.lon };
  document.getElementById('distance-head').hidden = false;
  // The markers do not move, and neither does the view the person chose; one nobody has touched yet goes to
  // where they are (unless a page asked for a place or a system).
  renderPlaces({ keepView: true });
  if (mapState && focused && !viewSettled && !focusId && !focusSystem)
    centreOnPosition(mapState.map);
}
