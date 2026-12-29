// /tramitar: what the federation's application asks for each license that is paid and not processed
// yet, in the order it asks, with a button that copies each value. The licenses come from
// GET /licenses?year= and the data of the people from GET /users. Admin and board read; an admin
// ticks the ones being sent and processes them together, which also records what the federation is
// paid (POST /licenses/process).
import {
  apiFetch,
  escapeHtml,
  formatCurrency,
  hasAnyRole,
  showError,
  showFeedback,
} from './api.js';
import { initPage } from './layout.js';
import { initModal, openModal } from './modal.js';
import {
  accountOptions,
  loadPaymentAccounts,
  rememberAccount,
  rememberedAccount,
} from './payment-accounts.js';

const user = await initPage({ requireAnyRole: ['admin', 'board'] });
const isAdmin = hasAnyRole(user, ['admin']);

const yearSelect = document.getElementById('year-select');
const body = document.getElementById('processing-body');
const summary = document.getElementById('summary');

const LAST_ACCOUNT_KEY = 'katiuskas:federation-account';
const selectionTotal = document.getElementById('selection-total');
const selectionBreakdown = document.getElementById('selection-breakdown');
const processButton = document.getElementById('process-button');
const processDialog = document.getElementById('process-dialog');
const processForm = document.getElementById('process-form');
initModal(processDialog, processForm);

let pendingLicenses = [];
const selected = new Set(); // ids of the ticked licenses
const COLUMNS = 11;
const GENDERS = { male: 'Masculino', female: 'Femenino' };

// A birth date as dd/mm/yyyy, read from the text so that no time zone moves it a day.
function birthDate(iso) {
  return iso.slice(0, 10).split('-').reverse().join('/');
}

// An email or a phone field may hold several values separated by spaces: each is copied on its own.
function several(value) {
  return value?.split(/\s+/).filter(Boolean) ?? [];
}

function cell(...values) {
  const present = values.filter(Boolean);
  if (present.length === 0) return '<td><span class="badge">Falta</span></td>';
  const items = present.map(
    (
      v,
    ) => `<div class="copy-value"><span${v.includes('@') ? ' class="breakable"' : ''}>${escapeHtml(v)}</span>
      <button type="button" class="btn btn-secondary btn-small" data-copy="${escapeHtml(v)}">Copiar</button></div>`,
  );
  return `<td>${items.join('')}</td>`;
}

// A DNI or NIE with its leading zeros: 1234567A is 01234567A. Anything else (a passport) stays as it
// is on file.
function nationalId(value) {
  const plain = value?.replace(/[\s.-]/g, '').toUpperCase() ?? '';
  const match = plain.match(/^([XYZ]?)(\d+)([A-Z])$/);
  if (!match) return value;
  const [, prefix, digits, letter] = match;
  return prefix + digits.padStart(prefix ? 7 : 8, '0') + letter;
}

// Under the type, in the first column, so that it is in sight without scrolling the table sideways.
function selectBox(license) {
  if (!isAdmin) return '';
  const checked = selected.has(license.id) ? ' checked' : '';
  return `<label class="checkbox-label select-license"><input type="checkbox" data-select="${license.id}"${checked}> Tramitar</label>`;
}

function rowHtml(license, person) {
  return `<tr>${[
    cell(license.type).replace('</td>', `${selectBox(license)}</td>`),
    cell(nationalId(person.national_id)),
    cell(person.last_name.toLocaleUpperCase('es')),
    cell(person.first_name.toLocaleUpperCase('es')),
    cell(...several(person.email)),
    cell(birthDate(person.birth_date)),
    cell(GENDERS[person.gender]),
    cell(...several(person.phone)),
    cell(person.address),
    cell(person.city),
    cell(person.postal_code),
  ].join('')}</tr>`;
}

async function load() {
  try {
    const [licenses, users] = await Promise.all([
      apiFetch(`/licenses?year=${yearSelect.value}`),
      apiFetch('/users'),
    ]);
    const people = new Map(users.map((u) => [u.login, u]));
    const pending = licenses
      .filter((l) => l.club_processed && l.paid && !l.processed_on)
      .map((l) => [l, people.get(l.user_login)])
      .sort(([, a], [, b]) =>
        `${a.last_name} ${a.first_name}`.localeCompare(`${b.last_name} ${b.first_name}`, 'es'),
      );
    pendingLicenses = pending.map(([l]) => l);
    // What was ticked and is no longer pending is not ticked any more.
    for (const id of selected) {
      if (!pendingLicenses.some((l) => l.id === id)) selected.delete(id);
    }
    body.innerHTML = pending.length
      ? pending.map(([l, p]) => rowHtml(l, p)).join('')
      : `<tr><td colspan="${COLUMNS}">No hay ninguna licencia pagada y sin tramitar.</td></tr>`;
    summary.textContent = `${pending.length} ${pending.length === 1 ? 'licencia' : 'licencias'} por tramitar.`;
    renderSelection();
  } catch (err) {
    showError(err.message);
  }
}

// The year of the address (the link of /cuotas carries the one chosen there), this one by default;
// in December the next one is offered too, as on /cuotas.
function loadYears() {
  const today = new Date();
  const now = today.getFullYear();
  const asked = Number(new URLSearchParams(location.search).get('year')) || now;
  const years = new Set([now - 1, now, asked]);
  if (today.getMonth() === 11) years.add(now + 1);
  yearSelect.innerHTML = [...years]
    .sort((a, b) => b - a)
    .map((y) => `<option value="${y}">${y}</option>`)
    .join('');
  yearSelect.value = String(asked);
}

function selectedLicenses() {
  return pendingLicenses.filter((l) => selected.has(l.id));
}

function total(licenses) {
  // In cents, so that adding does not leave a long tail of decimals.
  return licenses.reduce((sum, l) => sum + Math.round((l.price ?? 0) * 100), 0) / 100;
}

function countText(n) {
  return `${n} ${n === 1 ? 'licencia' : 'licencias'}`;
}

// A line for each type and price (two licenses of a type may have been entered at different prices):
// "2 licencias «A BASICA» × 56,00 € = 112,00 €", and below them the sum of all.
function renderSelection() {
  const chosen = selectedLicenses();
  const groups = new Map();
  for (const l of chosen) {
    const name = l.extends_license_id ? `${l.type} (ampliación)` : l.type;
    const key = JSON.stringify([name, l.price ?? 0]);
    if (!groups.has(key)) groups.set(key, { name, price: l.price ?? 0, licenses: [] });
    groups.get(key).licenses.push(l);
  }
  selectionBreakdown.innerHTML = [...groups.values()]
    .sort((a, b) => a.name.localeCompare(b.name, 'es') || a.price - b.price)
    .map(
      (g) =>
        `<li>${countText(g.licenses.length)} «${escapeHtml(g.name)}» × ${escapeHtml(formatCurrency(g.price))} = ${escapeHtml(formatCurrency(total(g.licenses)))}</li>`,
    )
    .join('');
  selectionTotal.innerHTML = chosen.length
    ? `<strong>Total: ${countText(chosen.length)}, ${escapeHtml(formatCurrency(total(chosen)))}</strong>`
    : 'Ninguna.';
  processButton.disabled = chosen.length === 0;
}

body.addEventListener('change', (event) => {
  const box = event.target.closest('input[data-select]');
  if (!box) return;
  const id = Number(box.dataset.select);
  if (box.checked) selected.add(id);
  else selected.delete(id);
  renderSelection();
});

processButton.addEventListener('click', async () => {
  let accounts;
  try {
    accounts = await loadPaymentAccounts();
  } catch (err) {
    showError(err.message);
    return;
  }
  const chosen = selectedLicenses();
  document.getElementById('process-count').textContent =
    `Se marcan como tramitadas ${countText(chosen.length)}.`;
  document.getElementById('process-account').innerHTML = accountOptions(
    accounts.assets,
    rememberedAccount(LAST_ACCOUNT_KEY),
  );
  document.getElementById('process-amount').value = total(chosen).toFixed(2);
  document.getElementById('process-date').value = new Date().toLocaleDateString('sv-SE');
  const hint = document.getElementById('process-hint');
  hint.textContent = accounts.federation
    ? `El pago se anota en Contabilidad en «${accounts.federation.name}». El importe propuesto es la suma de los precios: cámbialo si la federación cobra otra cosa.`
    : 'No hay ninguna cuenta marcada para pagar a la federación: se marca al editar una cuenta de gastos, en Contabilidad.';
  processForm.querySelector('button[type="submit"]').disabled = !accounts.federation;
  openModal(processDialog);
});

processForm.addEventListener('submit', async (event) => {
  event.preventDefault();
  const submit = processForm.querySelector('button[type="submit"]');
  submit.disabled = true;
  const account = document.getElementById('process-account').value;
  const count = selected.size;
  try {
    await apiFetch('/licenses/process', {
      method: 'POST',
      body: JSON.stringify({
        license_ids: [...selected],
        account_id: Number(account),
        amount: Number(document.getElementById('process-amount').value),
        occurred_on: document.getElementById('process-date').value,
      }),
    });
    rememberAccount(LAST_ACCOUNT_KEY, account);
    processDialog.close();
    selected.clear();
    showFeedback(`${countText(count)} marcadas como tramitadas y pago apuntado.`);
    await load();
  } catch (err) {
    showError(err.message);
  } finally {
    submit.disabled = false;
  }
});

body.addEventListener('click', async (event) => {
  const button = event.target.closest('button[data-copy]');
  if (!button) return;
  try {
    await navigator.clipboard.writeText(button.dataset.copy);
    button.textContent = '¡Copiado!';
  } catch {
    button.textContent = 'No se pudo copiar';
  }
  setTimeout(() => {
    button.textContent = 'Copiar';
  }, 1500);
});

yearSelect.addEventListener('change', () => {
  selected.clear();
  history.replaceState(null, '', `?year=${yearSelect.value}`);
  load();
});
loadYears();
await load();
