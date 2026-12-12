import { apiFetch, showError, showFeedback } from './api.js';
import { openModal } from './modal.js';
import { buildDialog } from './place-dialog.js';

// How open a place is (admin and board only): three levels, each for the club alone or for more, and a lock
// for the places that must never be public.
//
// The catalogue speaks two dialects. While it is part of this program a level is `club` or `public`;
// once it is a project of its own (`cuevasysimas`) it is `private` (the club), `registered` (anybody with
// an account on the site) or `public`, and there is a fourth setting, who may edit the place besides the
// club (`private` or `registered`). Which one it is the answer says: `edit` is only there in the second.
// The old name `club` is still read by the new catalogue, so the dialog needs no switch in the day of the
// change, only the answer.

export const AUDIENCE_LABELS = {
  club: 'Solo el club',
  private: 'Solo el club',
  registered: 'Personas registradas',
  public: 'Público',
};

const EDITOR_LABELS = { private: 'Solo el club', registered: 'Cualquier persona registrada' };

// The levels from the closest to the most open, in each dialect.
const LEVELS = { old: ['club', 'public'], current: ['private', 'registered', 'public'] };
const CLOSED = { old: 'club', current: 'private' };

const dialectOf = (visibility) => ('edit' in (visibility ?? {}) ? 'current' : 'old');

// What the page says of how open a place is, in one line.
export function visibilityText(visibility) {
  if (!visibility) return '';
  const { place, location, content, edit, protected: locked } = visibility;
  const lock = locked ? ' · Protegido: no puede ser público' : '';
  if (place === 'club' || place === 'private') return `Solo para el club${lock}`;
  const editors = edit === 'registered' ? ' · Edita: cualquier persona registrada' : '';
  return (
    `Lugar: ${AUDIENCE_LABELS[place].toLowerCase()} · ` +
    `Localización: ${AUDIENCE_LABELS[location].toLowerCase()} · ` +
    `Contenido: ${AUDIENCE_LABELS[content].toLowerCase()}${editors}${lock}`
  );
}

const levelField = (name, label, hint, attributes = '') => `
  <div class="field span-2"${attributes}>
    <label for="pv-${name}">${label}</label>
    <select id="pv-${name}" name="${name}"></select>
    <p class="hint">${hint}</p>
  </div>`;

const setOptions = (select, values, labels) => {
  select.innerHTML = values.map((v) => `<option value="${v}">${labels[v]}</option>`).join('');
};

let dialog = null;

function ensureDialog() {
  if (dialog) return dialog;
  const built = buildDialog(
    'visibility-dialog',
    `
    <h3>Visibilidad del lugar</h3>
    <p class="hint" id="pv-intro"></p>
    <form id="visibility-form">
      <div class="field-grid">
        ${levelField('place', 'El lugar', 'Que existe, con su nombre, tipo, estado, zona y medidas.')}
        ${levelField('location', 'La localización', 'Las coordenadas, los demás puntos y cómo llegar. No puede estar más abierta que el lugar.')}
        ${levelField('content', 'El contenido', 'La descripción, la ficha técnica y los ficheros. No puede estar más abierto que el lugar.')}
        ${levelField('edit', 'Quién puede editarlo', 'Además del club, que siempre puede. No puede estar más abierto que el lugar.', ' id="pv-edit-field" hidden')}
        <div class="field span-2">
          <label class="checkbox-label" for="pv-protected"><input id="pv-protected" name="protected" type="checkbox"> Lugar protegido</label>
          <p class="hint">
            Para murciélagos, yacimientos o terrenos privados: un lugar protegido no puede tener nada
            público. Quién lo escribió y las actividades que fueron nunca son públicos.
          </p>
        </div>
      </div>
      <div class="panel-actions">
        <button type="submit" class="btn btn-primary">Guardar</button>
        <button type="button" class="btn btn-secondary" data-modal-close>Cancelar</button>
      </div>
    </form>`,
  );
  dialog = { ...built, dialect: 'old', sync: () => {} };
  return dialog;
}

// The options of each field in the dialect of the answer, and the rules that keep the form from sending
// what the server would refuse: a location, a content or an editor cannot be more open than the place
// (`rank`), and a protected place is closed at every level.
function setUp(state, dialect) {
  const { form, dialog: el } = state;
  const levels = LEVELS[dialect];
  const closed = CLOSED[dialect];
  const rank = (value) => levels.indexOf(value);
  state.dialect = dialect;
  const fields = form.elements;
  el.querySelector('#pv-intro').textContent =
    dialect === 'current'
      ? 'Quien no pueda ver el lugar no sabe que existe. «Personas registradas» son las que tienen cuenta en Cuevas y simas.'
      : 'Ahora mismo nada es público: esto dice qué se enseñaría el día que se abra el catálogo. Quien no pueda ver el lugar no sabe que existe.';
  el.querySelector('#pv-edit-field').hidden = dialect !== 'current';
  for (const name of ['place', 'location', 'content'])
    setOptions(fields[name], levels, AUDIENCE_LABELS);
  setOptions(fields.edit, ['private', 'registered'], EDITOR_LABELS);

  state.sync = () => {
    const { place, location, content, edit, protected: locked } = fields;
    if (locked.checked) place.value = closed;
    place.disabled = locked.checked;
    const limit = locked.checked ? 0 : rank(place.value);
    for (const field of [location, content, edit]) {
      for (const option of field.options) option.disabled = rank(option.value) > limit;
      if (rank(field.value) > limit) field.value = closed;
      field.disabled = limit === 0;
    }
  };
  form.onchange = state.sync;
}

// Opens the dialog for `place`; `onSaved` runs once it is saved.
export function openVisibilityDialog({ place, onSaved }) {
  const state = ensureDialog();
  const { dialog: el, form } = state;
  const dialect = dialectOf(place.visibility);
  if (state.dialect !== dialect || !form.elements.place.options.length) setUp(state, dialect);
  const visibility = place.visibility ?? {
    place: CLOSED[dialect],
    location: CLOSED[dialect],
    content: CLOSED[dialect],
    edit: 'private',
    protected: false,
  };
  form.elements.place.value = visibility.place;
  form.elements.location.value = visibility.location;
  form.elements.content.value = visibility.content;
  form.elements.edit.value = visibility.edit ?? 'private';
  form.elements.protected.checked = Boolean(visibility.protected);
  state.sync();
  form.onsubmit = async (event) => {
    event.preventDefault();
    // Disabled fields are not read by the form, so the values are taken from it by name.
    const body = {
      place: form.elements.place.value,
      location: form.elements.location.value,
      content: form.elements.content.value,
      protected: form.elements.protected.checked,
    };
    if (dialect === 'current') body.edit = form.elements.edit.value;
    try {
      await apiFetch(`/places/${place.id}/settings/visibility`, {
        method: 'PUT',
        body: JSON.stringify(body),
      });
    } catch (err) {
      showError(err.message);
      return;
    }
    el.close();
    showFeedback('Visibilidad guardada.');
    await onSaved?.();
  };
  openModal(el);
}
