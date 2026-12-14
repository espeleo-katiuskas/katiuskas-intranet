// /cuotas: one list with a row for each person and license of the year chosen: the person, the year,
// when the annual due was paid and, if they have a license, which one and when it was paid,
// processed and delivered. The dues come from GET /dues and the licenses from GET /licenses; the
// "Mostrar" filter picks what is still to do. An admin changes a license from its row ("Tramitación",
// "Pago"); a due is registered from its transaction in /cuenta.
import { apiFetch, escapeHtml, formatCurrency, formatDate, showError } from './api.js';
import { openLicensePaymentDialog, openLicenseProgressDialog } from './license-dialogs.js';
import { isAdminPage as isAdmin, personName } from './licenses.js';

const yearSelect = document.getElementById('year-select');
const filterSelect = document.getElementById('filter-select');
const body = document.getElementById('fees-body');
const summary = document.getElementById('summary');

let people = []; // { login, due: 'paid' | 'owed' | null, paidAt, licenses: [] }, by name
let licenses = [];

// What each filter asks of a row (a person with one of their licenses, or with none).
const FILTERS = {
  'unpaid-due': (p) => p.due === 'owed',
  'no-license': (p, l) => p.due === 'paid' && !l,
  unprocessed: (_p, l) => l?.price != null && l.paid && !l.processed_on,
  undelivered: (_p, l) => l?.price != null && l.processed_on && !l.delivered_on,
};

function dueCell(p) {
  if (p.due === 'paid') return p.paidAt ? formatDate(p.paidAt) : 'Pagada';
  if (p.due === 'owed') return '<span class="badge">Por pagar</span>';
  return '—';
}

function licensePayment(l) {
  if (l.paid) return l.paid_on ? formatDate(l.paid_on) : 'Pagada';
  if (l.price == null) return '—';
  return `<span class="badge">Por pagar</span> ${escapeHtml(formatCurrency(l.price))}`;
}

function rowHtml(p, l) {
  const person = `<td><a href="/socio?login=${encodeURIComponent(p.login)}">${escapeHtml(personName(p.login))}</a></td>`;
  const common = `${person}<td>${yearSelect.value}</td><td class="nowrap">${dueCell(p)}</td>`;
  if (!l)
    return `<tr>${common}<td>—</td><td>—</td><td>—</td><td>—</td>${isAdmin ? '<td></td>' : ''}</tr>`;
  return `<tr>${common}
    <td>${escapeHtml(l.type)}${l.extends_license_id ? ' <span class="badge">ampliación</span>' : ''}</td>
    <td class="nowrap">${licensePayment(l)}</td>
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
  </tr>`;
}

function render() {
  const keep = FILTERS[filterSelect.value];
  const rows = [];
  for (const p of people) {
    if (p.licenses.length === 0) {
      if (!keep || keep(p, null)) rows.push(rowHtml(p, null));
      continue;
    }
    for (const l of p.licenses) if (!keep || keep(p, l)) rows.push(rowHtml(p, l));
  }
  body.innerHTML = rows.length
    ? rows.join('')
    : `<tr><td colspan="${isAdmin ? 8 : 7}">No hay nadie con este filtro.</td></tr>`;
  const owed = people.filter((p) => p.due === 'owed').length;
  summary.textContent = `${people.length} personas, ${owed} sin pagar la cuota.`;
}

function merge(dues, list) {
  const byLogin = new Map();
  const get = (login) => {
    if (!byLogin.has(login)) byLogin.set(login, { login, due: null, paidAt: null, licenses: [] });
    return byLogin.get(login);
  };
  for (const d of dues.paid) Object.assign(get(d.user_login), { due: 'paid', paidAt: d.paid_at });
  for (const u of dues.unpaid) get(u.user_login).due = 'owed';
  for (const l of list) get(l.user_login).licenses.push(l);
  return [...byLogin.values()].sort((a, b) =>
    personName(a.login).localeCompare(personName(b.login), 'es'),
  );
}

async function load() {
  try {
    const year = Number(yearSelect.value);
    const [dues, list] = await Promise.all([
      apiFetch(`/dues?year=${year}`),
      apiFetch(`/licenses?year=${year}`),
    ]);
    licenses = list;
    people = merge(dues, list);
    render();
  } catch (err) {
    showError(err.message);
  }
}

// The years offered are the ones that have dues or licenses, plus this one and the next (a license
// asked for in December covers the following year).
async function loadYears() {
  const now = new Date().getFullYear();
  const [all, dues] = await Promise.all([apiFetch('/licenses'), apiFetch('/dues')]);
  const years = [...new Set([now + 1, now, ...all.map((l) => l.year), ...dues.years])].sort(
    (a, b) => b - a,
  );
  yearSelect.innerHTML = years.map((y) => `<option value="${y}">${y}</option>`).join('');
  yearSelect.value = String(now);
}

body.addEventListener('click', (event) => {
  const progress = event.target.closest('button[data-progress]');
  const payment = event.target.closest('button[data-payment]');
  const button = progress ?? payment;
  if (!button) return;
  const l = licenses.find(
    (x) => x.id === Number(button.dataset.progress ?? button.dataset.payment),
  );
  const options = { who: personName(l.user_login), onSaved: load };
  if (progress) openLicenseProgressDialog(l, options);
  else openLicensePaymentDialog(l, options);
});

yearSelect.addEventListener('change', load);
filterSelect.addEventListener('change', render);
await loadYears();
await load();
