import {
  apiFetch,
  escapeHtml,
  formatCurrency,
  formatDate,
  hasAnyRole,
  renderPickerOptions,
  resolvePickerId,
  showError,
  showFeedback,
} from './api.js';
import { initPage } from './layout.js';
import { initModal, openModal } from './modal.js';
import { openLicensePaymentDialog, openLicenseProgressDialog } from './license-dialogs.js';

// Admin and board read every license; only admin changes anything (the API is the authority, this
// decides whether the buttons and the catalog of types show).
const user = await initPage({ requireAnyRole: ['admin', 'board'] });
const isAdmin = hasAnyRole(user, ['admin']);

const yearSelect = document.getElementById('year-select');
const pendingSelect = document.getElementById('pending-select');
const body = document.getElementById('licenses-body');

let names = {}; // login -> "Nombre Apellidos"
let personEntries = []; // the same, for the picker of "+ Licencia"
let licenses = [];
let types = [];
let typesById = {};

function personName(login) {
  return names[login] ?? login;
}

function paymentCell(l) {
  if (!l.paid && l.price == null) return '—';
  if (!l.paid) return '<span class="badge">Por pagar</span>';
  return l.paid_on ? formatDate(l.paid_on) : 'Pagada';
}

function renderLicenses() {
  if (licenses.length === 0) {
    body.innerHTML = '<tr><td colspan="8">No hay licencias con estos filtros.</td></tr>';
    return;
  }
  body.innerHTML = licenses
    .map(
      (l) => `<tr>
        <td><a href="/socio?login=${encodeURIComponent(l.user_login)}">${escapeHtml(personName(l.user_login))}</a></td>
        <td>${escapeHtml(l.type)}${l.extends_license_id ? ' <span class="badge">ampliación</span>' : ''}</td>
        <td>${l.year}</td>
        <td class="balance-cell">${l.price == null ? '—' : formatCurrency(l.price)}</td>
        <td class="nowrap">${paymentCell(l)}</td>
        <td class="nowrap">${l.processed_on ? formatDate(l.processed_on) : '<span class="badge">Pendiente</span>'}</td>
        <td class="nowrap">${l.delivered_on ? formatDate(l.delivered_on) : l.processed_on ? '<span class="badge">Pendiente</span>' : '—'}</td>
        ${
          isAdmin
            ? `<td class="nowrap">
                <button type="button" class="btn btn-secondary btn-small" data-progress="${l.id}">Tramitación</button>
                ${l.price == null && !l.paid ? '' : `<button type="button" class="btn btn-secondary btn-small" data-payment="${l.id}">Pago</button>`}
              </td>`
            : ''
        }
      </tr>`,
    )
    .join('');
}

async function loadLicenses() {
  const query = new URLSearchParams();
  if (yearSelect.value) query.set('year', yearSelect.value);
  if (pendingSelect.value) query.set('pending', pendingSelect.value);
  try {
    licenses = await apiFetch(`/licenses${query.size ? `?${query}` : ''}`);
    renderLicenses();
  } catch (err) {
    showError(err.message);
  }
}

// The years offered are the ones that have licenses, plus this one and the next (a license asked for
// in December covers the following year).
async function loadYears() {
  const all = await apiFetch('/licenses');
  const now = new Date().getFullYear();
  const years = [...new Set([now + 1, now, ...all.map((l) => l.year)])].sort((a, b) => b - a);
  yearSelect.innerHTML =
    '<option value="">Todos</option>' +
    years.map((y) => `<option value="${y}">${y}</option>`).join('');
  yearSelect.value = String(now);
}

async function loadPeople() {
  try {
    const people = await apiFetch('/users');
    names = Object.fromEntries(people.map((p) => [p.login, `${p.first_name} ${p.last_name}`]));
    personEntries = people
      .map((p) => ({ id: p.login, label: names[p.login] }))
      .sort((a, b) => a.label.localeCompare(b.label, 'es'));
  } catch {
    names = {};
  }
}

body.addEventListener('click', (event) => {
  const progress = event.target.closest('button[data-progress]');
  const payment = event.target.closest('button[data-payment]');
  const button = progress ?? payment;
  if (!button) return;
  const l = licenses.find(
    (x) => x.id === Number(button.dataset.progress ?? button.dataset.payment),
  );
  const options = { who: personName(l.user_login), onSaved: loadLicenses };
  if (progress) openLicenseProgressDialog(l, options);
  else openLicensePaymentDialog(l, options);
});

// "+ Licencia": a license is asked for in the person's own page, which opens its dialog.
if (isAdmin) {
  const personDialog = document.getElementById('person-dialog');
  const personInput = document.getElementById('person-input');
  initModal(personDialog);
  document.getElementById('new-license-button').addEventListener('click', () => {
    document.getElementById('person-options').innerHTML = renderPickerOptions(personEntries);
    personInput.value = '';
    openModal(personDialog);
    personInput.focus();
  });
  document.getElementById('person-continue').addEventListener('click', () => {
    const login = resolvePickerId(personEntries, personInput.value);
    if (!login) {
      showError('Elige un socio de la lista.');
      return;
    }
    window.location.href = `/socio?login=${encodeURIComponent(login)}&nueva-licencia=1`;
  });
}

yearSelect.addEventListener('change', loadLicenses);
pendingSelect.addEventListener('change', loadLicenses);

// ---- Types and their prices (admin) ----

const typesBody = document.getElementById('types-body');
const typeDialog = document.getElementById('type-dialog');
initModal(typeDialog);
let editingType = null;

function ageText(t) {
  if (t.min_age == null && t.max_age == null) return '—';
  if (t.max_age == null) return `${t.min_age} o más`;
  return `${t.min_age ?? 0} a ${t.max_age}`;
}

// A club has prices for many years, so the table shows only the latest few and says how many more
// there are; the dialog of the type lists them all.
const PRICES_SHOWN = 2;

function pricesText(t) {
  if (!t.prices.length) return '—';
  const latest = [...t.prices].reverse();
  const text = latest
    .slice(0, PRICES_SHOWN)
    .map((p) => `${p.year}: ${formatCurrency(p.price)}`)
    .join(', ');
  const more = latest.length - PRICES_SHOWN;
  return more > 0 ? `${text} (y ${more} más)` : text;
}

function renderTypes() {
  typesBody.innerHTML = types
    .map(
      (t) => `<tr>
        <td>${escapeHtml(t.name)}</td>
        <td>${t.can_process ? 'Sí' : 'No'}</td>
        <td class="nowrap">${ageText(t)}</td>
        <td>${escapeHtml(pricesText(t))}</td>
        <td>${t.extendable_from.map((id) => escapeHtml(typesById[id]?.name ?? id)).join(', ') || '—'}</td>
        <td class="nowrap"><button type="button" class="btn btn-secondary btn-small" data-type="${t.id}">Editar</button></td>
      </tr>`,
    )
    .join('');
}

async function loadTypes() {
  types = await apiFetch('/license-types');
  typesById = Object.fromEntries(types.map((t) => [t.id, t]));
  renderTypes();
}

function renderPrices() {
  const box = document.getElementById('type-prices');
  box.innerHTML = editingType.prices.length
    ? `<ul>${[...editingType.prices]
        .reverse()
        .map(
          (p) => `<li>${p.year}: ${escapeHtml(formatCurrency(p.price))}
            <button type="button" class="btn btn-danger btn-small" data-remove-price="${p.year}">Quitar</button></li>`,
        )
        .join('')}</ul>`
    : '<p class="hint">Sin precios: el club no puede pedir este tipo para ningún año.</p>';
}

function openTypeDialog(t) {
  editingType = t;
  document.getElementById('type-dialog-title').textContent = t.name;
  document.getElementById('type-can-process').checked = t.can_process;
  document.getElementById('type-min-age').value = t.min_age ?? '';
  document.getElementById('type-max-age').value = t.max_age ?? '';
  document.getElementById('type-extendable').innerHTML = types
    .filter((other) => other.id !== t.id)
    .map(
      (other) => `<label class="check-item"><input type="checkbox" value="${other.id}"
        ${t.extendable_from.includes(other.id) ? 'checked' : ''}> ${escapeHtml(other.name)}</label>`,
    )
    .join('');
  document.getElementById('price-year').value = new Date().getFullYear();
  document.getElementById('price-amount').value = '';
  renderPrices();
  openModal(typeDialog);
}

// The price buttons act at once (they are their own requests), so what the dialog says about the
// type is refreshed from the answer, leaving what is typed in the rest of the dialog alone.
async function priceChanged(updated) {
  editingType = updated;
  await loadTypes();
  renderPrices();
}

if (isAdmin) {
  typesBody.addEventListener('click', (event) => {
    const button = event.target.closest('button[data-type]');
    if (button) openTypeDialog(typesById[Number(button.dataset.type)]);
  });

  const intOrNull = (id) => {
    const v = document.getElementById(id).value;
    return v === '' ? null : Number(v);
  };

  document.getElementById('save-type').addEventListener('click', async (event) => {
    event.target.disabled = true;
    try {
      await apiFetch(`/license-types/${editingType.id}`, {
        method: 'PUT',
        body: JSON.stringify({
          can_process: document.getElementById('type-can-process').checked,
          min_age: intOrNull('type-min-age'),
          max_age: intOrNull('type-max-age'),
          extendable_from: [...document.querySelectorAll('#type-extendable input:checked')].map(
            (box) => Number(box.value),
          ),
        }),
      });
      showFeedback('Tipo de licencia guardado.');
      typeDialog.close();
      await loadTypes();
    } catch (err) {
      showError(err.message);
    } finally {
      event.target.disabled = false;
    }
  });

  document.getElementById('save-price').addEventListener('click', async (event) => {
    const year = intOrNull('price-year');
    const price = intOrNull('price-amount');
    if (!year || price == null) {
      showError('Indica el año y el precio.');
      return;
    }
    event.target.disabled = true;
    try {
      await priceChanged(
        await apiFetch(`/license-types/${editingType.id}/prices/${year}`, {
          method: 'PUT',
          body: JSON.stringify({ price }),
        }),
      );
      document.getElementById('price-amount').value = '';
    } catch (err) {
      showError(err.message);
    } finally {
      event.target.disabled = false;
    }
  });

  document.getElementById('type-prices').addEventListener('click', async (event) => {
    const button = event.target.closest('button[data-remove-price]');
    if (!button) return;
    button.disabled = true;
    try {
      await priceChanged(
        await apiFetch(`/license-types/${editingType.id}/prices/${button.dataset.removePrice}`, {
          method: 'DELETE',
        }),
      );
    } catch (err) {
      button.disabled = false;
      showError(err.message);
    }
  });
}

await Promise.all([loadPeople(), loadYears(), isAdmin ? loadTypes() : null]);
await loadLicenses();
