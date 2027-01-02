// "+ Licencia": `POST /users/{login}/licenses`, from a person's page and from a row of /cuotas. A
// license of a type the club processes is paid when it is entered, at the price of that type for the
// year (an extension, the difference with the license it extends): the dialog asks for the account
// the money goes into and the API records the payment in the accounting; only a person who has paid
// the annual due of the year can have one. Processing it and delivering it are done afterwards
// (`license-dialogs.js`). A license of any other type is one somebody got elsewhere: it is only
// recorded, already done and with no price. The dialog is built the first time it is opened.
import { ageVerb } from './age-verb.js';
import { apiFetch, escapeHtml, formatCurrency, showError, showFeedback } from './api.js';
import { initModal, openModal } from './modal.js';
import {
  accountOptions,
  loadPaymentAccounts,
  rememberAccount,
  rememberedAccount,
} from './payment-accounts.js';

const LAST_ACCOUNT_KEY = 'katiuskas:license-account';

let dialog = null;
// What the open dialog works with: { login, birthYear, birthMonthDay, dueYears, accounts, types,
// typesById, licenses, onSaved }. `dueYears` are the years the person has paid the annual due of
// (null if it could not be read, and then nothing is held back), `accounts` those of the payment. `birthYear` is null if it is not known, and then every type is offered;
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
    <p class="hint">Si el club tramita el tipo, la licencia se paga aquí, al precio de ese año, y
      después se anotan su tramitación y su entrega; solo puede tenerla quien ha pagado la cuota de
      ese año. Para una licencia de otro tipo, por ejemplo porque la persona se ha federado en otro
      sitio, solo se anota que existe.</p>
    <div class="field-grid">
      <div class="field">
        <label for="al-license-type">Tipo de licencia</label>
        <select id="al-license-type"></select>
      </div>
      <div class="field" id="al-other-detail-field" hidden>
        <label for="al-other-detail">¿Cuál?</label>
        <input id="al-other-detail" type="text">
      </div>
      <div class="field" id="al-obtained-field">
        <label for="al-obtained-date">Fecha de tramitación</label>
        <input id="al-obtained-date" type="date">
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
    <div class="field-grid" id="al-payment" hidden>
      <div class="field">
        <label for="al-account">Cuenta en la que se ingresa</label>
        <select id="al-account"></select>
      </div>
      <div class="field">
        <label for="al-paid-on">Fecha del cobro</label>
        <input id="al-paid-on" type="date">
      </div>
      <div class="field" id="al-income-field" hidden>
        <label for="al-income">Cuenta de ingresos</label>
        <select id="al-income"></select>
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
export function extensionCandidates(licenses, typesById, type, year) {
  const extended = new Set(licenses.map((l) => l.extends_license_id).filter(Boolean));
  return licenses.filter(
    (l) =>
      l.year === year &&
      l.processed_on &&
      !extended.has(l.id) &&
      typesById[l.license_type_id]?.can_process &&
      type?.extendable_from.includes(l.license_type_id),
  );
}

// The price of a type for a year: the one set for it or, if none, the latest of an earlier year (a
// price holds until the club changes it, as the API does).
export function priceOf(type, year) {
  const earlier = (type?.prices ?? []).filter((p) => p.year <= year);
  return earlier.length ? earlier.reduce((a, b) => (b.year > a.year ? b : a)).price : null;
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

// Offers only the types that fit: for the person's age, and, if they already have a license of the
// club that year, those the club does not process (somebody's own, from elsewhere) and the ones
// that extend it. The chosen one stays if it is still among them.
// Whether the temporary leaves cover every day of the year, several of them one after the other
// included (as the API decides it: `on_leave`).
export function onLeaveAllYear(all, year) {
  const day = 24 * 60 * 60 * 1000;
  const last = Date.UTC(year, 11, 31);
  let covered = Date.UTC(year, 0, 1); // the first day not covered yet
  const leaves = [...all].sort((a, b) => a.start_date.localeCompare(b.start_date));
  for (const leave of leaves) {
    const start = Date.parse(leave.start_date.slice(0, 10));
    if (start > covered) break;
    const end = leave.end_date ? Date.parse(leave.end_date.slice(0, 10)) : Number.POSITIVE_INFINITY;
    covered = Math.max(covered, end + day);
  }
  return covered > last;
}

function fillTypes() {
  const select = dialog.querySelector('#al-license-type');
  const chosen = select.value;
  const year = Number(dialog.querySelector('#al-year').value);
  const managed = managedOf(year);
  const onLeave = onLeaveAllYear(state.leaves, year);
  const upToDate = !onLeave && (state.dueYears == null || state.dueYears.has(year));
  const types = typesForAge(year).filter(
    (t) =>
      (upToDate || !t.can_process) &&
      (managed.length === 0 ||
        !t.can_process ||
        extensionCandidates(state.licenses, state.typesById, t, year).length > 0),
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
      `Solo salen los tipos que corresponden a los ${year - state.birthYear} años que ${ageVerb(year, state.birthMonthDay)} en ${year}.`,
    );
  }
  if (onLeave) {
    notes.push(
      `Está de baja temporal todo ${year}: no paga la cuota y el club no le tramita una licencia, solo se pueden anotar las que no tramita el club.`,
    );
  } else if (!upToDate) {
    notes.push(
      `No ha pagado la cuota de ${year}: hasta entonces solo se pueden anotar licencias que el club no tramita. Para una del club, apunta antes su cuota.`,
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
  const candidates = type?.can_process
    ? extensionCandidates(state.licenses, state.typesById, type, year)
    : [];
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
  // A license of the club is processed later (with "Gestionar"), so it has no date here; one the
  // club does not process is recorded as processed on the day somebody got it.
  dialog.querySelector('#al-obtained-field').hidden = Boolean(type?.can_process);

  // A license of the club is paid now, so the payment is asked for when it has a price.
  const price = type?.can_process ? priceOf(type, year) : null;
  const paying = price != null;
  dialog.querySelector('#al-payment').hidden = !paying;
  dialog.querySelector('#al-income-field').hidden = !paying || state.accounts?.licenses.length < 2;
  const save = dialog.querySelector('#save-add-license');
  save.textContent = paying ? 'Pagar y guardar' : 'Guardar';
  save.disabled = paying && (!state.accounts?.assets.length || !state.accounts?.licenses.length);
  if (paying && state.accounts && !state.accounts.licenses.length) {
    dialog.querySelector('#al-info').textContent +=
      ' No hay ninguna cuenta de ingresos marcada para licencias: se marca al editar la cuenta, en Contabilidad.';
  }
}

async function save() {
  const licenseTypeId = Number(dialog.querySelector('#al-license-type').value);
  const chosen = state.typesById[licenseTypeId];
  const otherDetail = dialog.querySelector('#al-other-detail').value.trim() || null;
  if (chosen?.is_other && !otherDetail) {
    showError('Indica de qué licencia se trata.');
    return;
  }
  const obtainedField = dialog.querySelector('#al-obtained-field');
  const processedOn = obtainedField.hidden ? null : dialog.querySelector('#al-obtained-date').value;
  const year = Number(dialog.querySelector('#al-year').value);
  if ((!obtainedField.hidden && !processedOn) || !year) {
    showError('Indica la fecha de tramitación de la licencia y el año que cubre.');
    return;
  }
  const extendsId = Number(dialog.querySelector('#al-extends').value) || null;
  const paying = !dialog.querySelector('#al-payment').hidden;
  const account = dialog.querySelector('#al-account').value;
  if (paying) rememberAccount(LAST_ACCOUNT_KEY, account);
  const incomeField = dialog.querySelector('#al-income-field');
  const button = dialog.querySelector('#save-add-license');
  button.disabled = true;
  try {
    await apiFetch(`/users/${encodeURIComponent(state.login)}/licenses`, {
      method: 'POST',
      body: JSON.stringify({
        license_type_id: licenseTypeId,
        other_detail: chosen?.is_other ? otherDetail : null,
        ...(processedOn && { processed_on: processedOn }),
        year,
        extends_license_id: extendsId,
        ...(paying && {
          account_id: Number(account),
          income_account_id: incomeField.hidden
            ? null
            : Number(dialog.querySelector('#al-income').value),
          occurred_on: dialog.querySelector('#al-paid-on').value || null,
        }),
      }),
    });
    showFeedback(paying ? 'Licencia pagada y añadida.' : 'Licencia añadida.');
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
  const encodedLogin = encodeURIComponent(login);
  // What is read about the person and the accounts; whatever cannot be read holds nothing back,
  // since the API checks the age, the annual due and the accounts anyway.
  const [person, dues, leaves, accounts] = await Promise.all([
    apiFetch(`/users/${encodedLogin}`).catch(() => null),
    apiFetch(`/users/${encodedLogin}/dues`).catch(() => null),
    apiFetch(`/users/${encodedLogin}/leaves`).catch(() => null),
    loadPaymentAccounts().catch(() => null),
  ]);
  const born = Number(person?.birth_date?.slice(0, 4));
  state = {
    login,
    birthYear: born > 1900 ? born : null,
    birthMonthDay: born > 1900 ? person.birth_date.slice(5, 10) : null,
    dueYears: dues ? new Set(dues.map((d) => d.year)) : null,
    leaves: leaves ?? [],
    accounts,
    types,
    typesById: Object.fromEntries(types.map((t) => [t.id, t])),
    licenses,
    onSaved,
  };
  dialog.querySelector('[data-who]').textContent = who;
  dialog.querySelector('[data-who]').hidden = !who;
  dialog.querySelector('#al-license-type').innerHTML = '';
  dialog.querySelector('#al-other-detail').value = '';
  dialog.querySelector('#al-obtained-date').value = new Date().toLocaleDateString('sv-SE');
  dialog.querySelector('#al-year').value = year;
  dialog.querySelector('#al-extends').value = '';
  dialog.querySelector('#al-paid-on').value = new Date().toLocaleDateString('sv-SE');
  dialog.querySelector('#al-account').innerHTML = accountOptions(
    accounts?.assets ?? [],
    rememberedAccount(LAST_ACCOUNT_KEY),
  );
  dialog.querySelector('#al-income').innerHTML = accountOptions(accounts?.licenses ?? []);
  refresh();
  openModal(dialog);
  dialog.querySelector('#al-license-type').focus();
}
