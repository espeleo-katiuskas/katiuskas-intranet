// "+ Licencia": `POST /users/{login}/licenses`, from a person's page and from a row of /cuotas. Of a
// type the club processes it makes a request, with the price of that type for the year (an
// extension, the difference with the license it extends); of any other type, a license somebody got
// elsewhere, already done and with no price. Paying it, processing it and delivering it are done
// afterwards (`license-dialogs.js`). The dialog is built the first time it is opened.
import { apiFetch, escapeHtml, formatCurrency, showError, showFeedback } from './api.js';
import { initModal, openModal } from './modal.js';

let dialog = null;
// What the open dialog works with: { login, birthYear, birthMonthDay, types, typesById, licenses,
// onSaved }. `birthYear` is null if it is not known, and then every type is offered;
// `birthMonthDay` is the birthday as 'MM-DD'.
let state = null;

function build() {
  const el = document.createElement('dialog');
  el.id = 'add-license-dialog';
  el.className = 'panel modal';
  el.innerHTML = `
    <button type="button" class="modal-close" data-modal-close aria-label="Cerrar">&times;</button>
    <h3>Añadir licencia</h3>
    <p class="hint" data-who></p>
    <p class="hint">Si el club tramita el tipo, queda como una solicitud con el precio de ese año, y
      después se anotan su pago, su tramitación y su entrega. Para una licencia de otro tipo, por
      ejemplo porque la persona se ha federado en otro sitio, solo se anota que existe.</p>
    <div class="field-grid">
      <div class="field">
        <label for="al-license-type">Tipo de licencia</label>
        <select id="al-license-type"></select>
      </div>
      <div class="field" id="al-other-detail-field" hidden>
        <label for="al-other-detail">¿Cuál?</label>
        <input id="al-other-detail" type="text">
      </div>
      <div class="field">
        <label for="al-issued-date">Fecha de obtención o de solicitud</label>
        <input id="al-issued-date" type="date">
      </div>
      <div class="field">
        <label for="al-year">Año que cubre</label>
        <input id="al-year" type="number" step="1">
      </div>
      <div class="field" id="al-extends-field" hidden>
        <label for="al-extends">Ampliación de</label>
        <select id="al-extends"></select>
      </div>
    </div>
    <p class="hint" id="al-age-hint" hidden></p>
    <p class="hint" id="al-info"></p>
    <div class="panel-actions">
      <button type="button" class="btn btn-primary btn-small" id="save-add-license">Guardar</button>
      <button type="button" class="btn btn-secondary btn-small" data-modal-close>Cancelar</button>
    </div>`;
  document.body.append(el);
  initModal(el);
  for (const id of ['al-license-type', 'al-year', 'al-extends']) {
    el.querySelector(`#${id}`).addEventListener('change', refresh);
  }
  for (const id of ['al-year']) {
    el.querySelector(`#${id}`).addEventListener('input', refresh);
  }
  el.querySelector('#save-add-license').addEventListener('click', save);
  return el;
}

// The licenses of the club of the year that the chosen type can extend: processed, of a type the
// club processes, and not extended yet.
function extensionCandidates(type, year) {
  const extended = new Set(state.licenses.map((l) => l.extends_license_id).filter(Boolean));
  return state.licenses.filter(
    (l) =>
      l.year === year &&
      l.processed_on &&
      !extended.has(l.id) &&
      state.typesById[l.license_type_id]?.can_process &&
      type?.extendable_from.includes(l.license_type_id),
  );
}

function priceOf(type, year) {
  return type?.prices.find((p) => p.year === year)?.price ?? null;
}

// The types that are for the person's age in the year: those with no age limits, and those whose
// range holds the year minus the year of birth.
function typesForAge(year) {
  if (state.birthYear == null || !year) return state.types;
  const age = year - state.birthYear;
  return state.types.filter(
    (t) => (t.min_age == null || age >= t.min_age) && (t.max_age == null || age <= t.max_age),
  );
}

// The person's licenses of the year that the club processes: a person has one of them a year, and
// any other of those can only be an extension of it.
function managedOf(year) {
  return state.licenses.filter(
    (l) => l.year === year && state.typesById[l.license_type_id]?.can_process,
  );
}

// "cumplió" for a year before this one, "cumplirá" for a later one or this one if the birthday has
// not come yet, "ha cumplido" for this one once it has come (or it is today).
function ageVerb(year) {
  const today = new Date();
  const thisYear = today.getFullYear();
  if (year < thisYear) return 'cumplió';
  if (year > thisYear) return 'cumplirá';
  const todayMonthDay = `${String(today.getMonth() + 1).padStart(2, '0')}-${String(today.getDate()).padStart(2, '0')}`;
  return state.birthMonthDay > todayMonthDay ? 'cumplirá' : 'ha cumplido';
}

// Offers only the types that fit: for the person's age, and, if they already have a license of the
// club that year, those the club does not process (somebody's own, from elsewhere) and the ones
// that extend it. The chosen one stays if it is still among them.
function fillTypes() {
  const select = dialog.querySelector('#al-license-type');
  const chosen = select.value;
  const year = Number(dialog.querySelector('#al-year').value);
  const managed = managedOf(year);
  const types = typesForAge(year).filter(
    (t) => managed.length === 0 || !t.can_process || extensionCandidates(t, year).length > 0,
  );
  select.innerHTML = types
    .map((t) => {
      const extension = managed.length > 0 && t.can_process;
      return `<option value="${t.id}">${escapeHtml(t.name)}${extension ? ' (ampliación)' : ''}</option>`;
    })
    .join('');
  if (types.some((t) => String(t.id) === chosen)) select.value = chosen;
  const notes = [];
  if (state.birthYear != null && year) {
    notes.push(
      `Solo salen los tipos que corresponden a los ${year - state.birthYear} años que ${ageVerb(year)} en ${year}.`,
    );
  }
  if (managed.length > 0) {
    notes.push(
      `Ya tiene la licencia ${managed.map((l) => l.type).join(', ')} de ${year}: no puede pedir otra nueva, solo una ampliación de ella o una licencia que no tramita el club.`,
    );
  }
  const hint = dialog.querySelector('#al-age-hint');
  hint.hidden = notes.length === 0;
  hint.textContent = notes.join(' ');
}

// Rebuilt whenever the type or the year change: the other detail ("Otra"), the license it could
// extend, and what it would cost.
function refresh() {
  fillTypes();
  const type = state.typesById[Number(dialog.querySelector('#al-license-type').value)];
  const year = Number(dialog.querySelector('#al-year').value);
  dialog.querySelector('#al-other-detail-field').hidden = !type?.is_other;

  const select = dialog.querySelector('#al-extends');
  const chosen = select.value;
  const candidates = type?.can_process ? extensionCandidates(type, year) : [];
  // With a license of the club already, what is asked for is an extension: there is no "new" one.
  const mustExtend = type?.can_process && managedOf(year).length > 0;
  select.innerHTML =
    (mustExtend ? '' : '<option value="">No: es una licencia nueva</option>') +
    candidates
      .map((l) => `<option value="${l.id}">${escapeHtml(`${l.type}, ${l.year}`)}</option>`)
      .join('');
  if (candidates.some((l) => String(l.id) === chosen)) select.value = chosen;
  dialog.querySelector('#al-extends-field').hidden = candidates.length === 0;
  dialog.querySelector('#al-extends').disabled = mustExtend && candidates.length === 1;

  let info;
  if (!type) {
    info = '';
  } else if (!type.can_process) {
    info =
      'El club no tramita este tipo: se anota como una licencia ya tramitada y entregada, sin precio. El club tramita los tipos que tienen precio: se pone en «Tipos de licencia y precios», en Cuotas.';
  } else {
    const price = priceOf(type, year);
    const base = state.licenses.find((l) => l.id === Number(select.value));
    const basePrice = base ? priceOf(state.typesById[base.license_type_id], year) : null;
    if (price == null) {
      info = `El club no tiene fijado el precio de este tipo para ${year}.`;
    } else if (base && basePrice != null) {
      info = `Precio de la ampliación: ${formatCurrency(price - basePrice)} (${formatCurrency(price)} menos ${formatCurrency(basePrice)}).`;
    } else {
      info = `Precio: ${formatCurrency(price)}.`;
    }
    if (type.min_age != null || type.max_age != null) {
      info += ` Para ${type.max_age == null ? `${type.min_age} años o más` : `${type.min_age ?? 0} a ${type.max_age} años`}.`;
    }
  }
  dialog.querySelector('#al-info').textContent = info;
}

async function save() {
  const licenseTypeId = Number(dialog.querySelector('#al-license-type').value);
  const chosen = state.typesById[licenseTypeId];
  const otherDetail = dialog.querySelector('#al-other-detail').value.trim() || null;
  if (chosen?.is_other && !otherDetail) {
    showError('Indica de qué licencia se trata.');
    return;
  }
  const issuedDate = dialog.querySelector('#al-issued-date').value;
  const year = Number(dialog.querySelector('#al-year').value);
  if (!issuedDate || !year) {
    showError('Indica la fecha de obtención y el año que cubre.');
    return;
  }
  const extendsId = Number(dialog.querySelector('#al-extends').value) || null;
  const button = dialog.querySelector('#save-add-license');
  button.disabled = true;
  try {
    await apiFetch(`/users/${encodeURIComponent(state.login)}/licenses`, {
      method: 'POST',
      body: JSON.stringify({
        license_type_id: licenseTypeId,
        other_detail: chosen?.is_other ? otherDetail : null,
        issued_date: issuedDate,
        year,
        extends_license_id: extendsId,
      }),
    });
    showFeedback('Licencia añadida.');
    dialog.close();
    await state.onSaved?.();
  } catch (err) {
    showError(err.message);
  } finally {
    button.disabled = false;
  }
}

// `types` is GET /license-types; `licenses` the person's licenses (the ones an extension can start
// from); `year` the year the license covers by default.
export async function openAddLicenseDialog({ login, who = '', types, licenses, year, onSaved }) {
  dialog ??= build();
  let birthYear = null;
  let birthMonthDay = null;
  try {
    const person = await apiFetch(`/users/${encodeURIComponent(login)}`);
    const year = Number(person.birth_date?.slice(0, 4));
    if (year > 1900) {
      birthYear = year;
      birthMonthDay = person.birth_date.slice(5, 10);
    }
  } catch {
    // Without the birth date every type is offered, and the API checks the age anyway.
  }
  state = {
    login,
    birthYear,
    birthMonthDay,
    types,
    typesById: Object.fromEntries(types.map((t) => [t.id, t])),
    licenses,
    onSaved,
  };
  dialog.querySelector('[data-who]').textContent = who;
  dialog.querySelector('[data-who]').hidden = !who;
  dialog.querySelector('#al-license-type').innerHTML = '';
  dialog.querySelector('#al-other-detail').value = '';
  dialog.querySelector('#al-issued-date').value = new Date().toLocaleDateString('sv-SE');
  dialog.querySelector('#al-year').value = year;
  dialog.querySelector('#al-extends').value = '';
  refresh();
  openModal(dialog);
  dialog.querySelector('#al-license-type').focus();
}
