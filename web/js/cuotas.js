// /cuotas: one list with a row for each person and license of the year chosen: the person, the year,
// when the annual due was paid and, if they have a license, which one and when it was paid,
// processed and delivered. The dues come from GET /dues and the licenses from GET /licenses; the
// "Mostrar" filter picks what is still to do. An admin changes a license from its row ("Tramitación",
// "Pago"), and from the row of a person records their due ("Cuota") or adds a license ("+ Licencia").
import {
  apiFetch,
  escapeHtml,
  formatCurrency,
  formatDate,
  normalizeForSearch,
  showError,
  showFeedback,
} from './api.js';
import { transactionAnchor } from './account-tree.js';
import { openDueDialog } from './due-dialog.js';
import './due-fees.js';
import { openAddLicenseDialog } from './license-add-dialog.js';
import { openLicenseDialog } from './license-dialogs.js';
import { isAdminPage as isAdmin, licenseTypes, personName } from './licenses.js';

const yearSelect = document.getElementById('year-select');
const filterSelect = document.getElementById('filter-select');
const body = document.getElementById('fees-body');
const summary = document.getElementById('summary');
const peopleSearch = document.getElementById('people-search');
const processingLink = document.getElementById('processing-link');

let people = []; // { login, due: 'paid' | 'owed' | null, paidAt, free, fee, licenses: [] }, by name
let licenses = [];

// What each filter asks of a row (a person with one of their licenses, or with none).
const FILTERS = {
  'unpaid-due': (p) => owes(p),
  'no-license': (p, l) => p.due === 'paid' && !l,
  unprocessed: (_p, l) => l?.club_processed && l.paid && !l.processed_on,
  undelivered: (_p, l) => l?.club_processed && l.processed_on && !l.delivered_on,
  // Nothing left to do: the due is paid and the license is delivered, or is one the club does not
  // process (which is only recorded, never delivered).
  done: (p, l) => p.due === 'paid' && l != null && (l.club_processed ? !!l.delivered_on : true),
};

// Who has to pay: a member with no due for the year whose age band costs something (one that costs
// nothing is not asked for money, only recorded).
function owes(p) {
  return p.due === 'owed' && p.fee !== 0;
}

function dueCell(p) {
  if (p.due === 'paid') {
    if (p.free) return 'Exenta';
    return transactionAnchor(p.transactionId, p.paidAt ? formatDate(p.paidAt) : 'Pagada');
  }
  if (p.onLeave) return '<span class="badge">Baja temporal</span>';
  if (p.due !== 'owed') return '—';
  if (p.fee === 0) return '<span class="badge">Sin cuota</span>';
  return `<span class="badge">Por pagar</span>${p.fee == null ? '' : ` ${escapeHtml(formatCurrency(p.fee))}`}`;
}

function licensePayment(l) {
  if (l.paid) {
    return transactionAnchor(l.transaction_id, l.paid_on ? formatDate(l.paid_on) : 'Pagada');
  }
  if (l.price == null) return '—';
  return `<span class="badge">Por pagar</span> ${escapeHtml(formatCurrency(l.price))}`;
}

// The buttons that are about the person and not about one license: shown on the first row of each
// person, so somebody with two licenses does not get them twice.
function personButtons(p) {
  const login = escapeHtml(p.login);
  return `<div>
    ${
      p.due === 'paid'
        ? `<button type="button" class="btn btn-secondary btn-small" data-remove-due="${login}">Quitar cuota</button>`
        : `<button type="button" class="btn btn-secondary btn-small" data-due="${login}">Cuota</button>`
    }
    <button type="button" class="btn btn-secondary btn-small" data-add-license="${login}">+ Licencia</button>
  </div>`;
}

function licenseButtons(l) {
  return `<div>
    <button type="button" class="btn btn-secondary btn-small" data-manage="${l.id}">Gestionar</button>
  </div>`;
}

// A license of a type the club does not process has no delivery: it is only obtained, on a single
// date (the processed one).
function deliveredText(l) {
  if (!l.club_processed) return '—';
  if (l.delivered_on) return formatDate(l.delivered_on);
  return l.processed_on ? '<span class="badge">Pendiente</span>' : '—';
}

// One row for each person, with their name, the year and the due once; what is about the licenses
// (which, paid, processed, delivered) goes one under another, a line for each, in the same order in
// every cell. `licenses` are the ones the filter keeps: none (`[null]`) for who has none.
function rowHtml(p, licenses) {
  const person = `<td><a href="/socio?login=${encodeURIComponent(p.login)}">${escapeHtml(personName(p.login))}</a></td>`;
  const lines = (render) =>
    licenses.map((l) => `<div class="license-line">${l ? render(l) : '—'}</div>`).join('');
  const actions = isAdmin
    ? `<td class="row-actions">${personButtons(p)}${licenses
        .filter(Boolean)
        .map(licenseButtons)
        .join('')}</td>`
    : '';
  return `<tr>${person}<td>${yearSelect.value}</td><td class="nowrap">${dueCell(p)}</td>
    <td>${lines((l) => `${escapeHtml(l.type)}${l.extends_license_id ? ' <span class="badge">ampliación</span>' : ''}`)}</td>
    <td class="nowrap">${lines(licensePayment)}</td>
    <td class="nowrap">${lines((l) => (l.processed_on ? formatDate(l.processed_on) : '<span class="badge">Pendiente</span>'))}</td>
    <td class="nowrap">${lines(deliveredText)}</td>
    ${actions}
  </tr>`;
}

// Every word typed has to be somewhere in the person's name, in any order.
function matchesSearch(p) {
  const words = normalizeForSearch(peopleSearch.value).split(/\s+/).filter(Boolean);
  const name = normalizeForSearch(personName(p.login));
  return words.every((word) => name.includes(word));
}

// The people a filter keeps: one counts once, whatever the number of their licenses that match, so
// that the number is that of the rows the filter shows. A person with no license is tried with none.
function keptLicenses(p, keep) {
  const candidates = p.licenses.length === 0 ? [null] : p.licenses;
  return candidates.filter((l) => !keep || keep(p, l));
}

// How many people of the year each option of "Mostrar" has, whatever is chosen or searched.
function renderSummary() {
  summary.innerHTML = [...filterSelect.options]
    .map((option) => {
      const count = people.filter((p) => keptLicenses(p, FILTERS[option.value]).length > 0).length;
      // "3 socios sin pagar la cuota", "1 socio con la cuota pagada y sin licencia"…
      const what = option.value
        ? option.text.replace(/^Socios /, '').replace(/^./, (c) => c.toLowerCase())
        : 'en total';
      return `<li><strong>${count}</strong> ${count === 1 ? 'socio' : 'socios'} ${escapeHtml(what)}</li>`;
    })
    .join('');
}

function render() {
  const keep = FILTERS[filterSelect.value];
  const rows = [];
  for (const p of people.filter(matchesSearch)) {
    // A person is one row, with the licenses that the filter keeps; none kept, no row.
    const kept = keptLicenses(p, keep);
    if (kept.length > 0) rows.push(rowHtml(p, kept));
  }
  body.innerHTML = rows.length
    ? rows.join('')
    : `<tr><td colspan="${isAdmin ? 8 : 7}">No hay nadie con este filtro o búsqueda.</td></tr>`;
  renderSummary();
}

function merge(dues, list) {
  const members = new Set(dues.members);
  const byLogin = new Map();
  const get = (login) => {
    if (!byLogin.has(login)) {
      byLogin.set(login, { login, due: null, paidAt: null, free: false, fee: null, licenses: [] });
    }
    return byLogin.get(login);
  };
  for (const d of dues.paid.filter((x) => members.has(x.user_login))) {
    Object.assign(get(d.user_login), {
      due: 'paid',
      dueId: d.id,
      paidAt: d.paid_at,
      free: !d.transaction_id,
      transactionId: d.transaction_id,
    });
  }
  for (const u of dues.unpaid) Object.assign(get(u.user_login), { due: 'owed', fee: u.amount });
  for (const login of dues.on_leave) get(login).onLeave = true;
  for (const l of list.filter((x) => members.has(x.user_login))) {
    get(l.user_login).licenses.push(l);
  }
  for (const login of members) get(login);
  return [...byLogin.values()].sort((a, b) =>
    personName(a.login).localeCompare(personName(b.login), 'es'),
  );
}

async function load() {
  try {
    const year = Number(yearSelect.value);
    processingLink.href = `/tramitar?year=${year}`;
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

// The years offered are all of them from the one before the first due or license on record to this
// one, or the next one in December (a license asked for then covers the following year).
async function loadYears() {
  const today = new Date();
  const now = today.getFullYear();
  const [all, dues] = await Promise.all([apiFetch('/licenses'), apiFetch('/dues')]);
  const first = Math.min(now, ...all.map((l) => l.year), ...dues.years) - 1;
  const last = today.getMonth() === 11 ? now + 1 : now;
  const years = [];
  for (let y = last; y >= first; y--) years.push(y);
  yearSelect.innerHTML = years.map((y) => `<option value="${y}">${y}</option>`).join('');
  yearSelect.value = String(now);
}

// Takes back a due that was recorded by mistake. Its transaction stays in the accounting, like that
// of a license whose payment is taken back, and so does a license of the year.
async function removeDue(login) {
  const p = people.find((x) => x.login === login);
  const year = Number(yearSelect.value);
  const warnings = [];
  if (p.transactionId) {
    warnings.push(
      'La transacción de su cobro se queda en Contabilidad: bórrala allí si no se cobró.',
    );
  }
  if (p.licenses.some((l) => l.club_processed)) {
    warnings.push('La licencia que tiene de ese año no se quita.');
  }
  const question = `¿Quitar la cuota de ${year} de ${personName(login)}?`;
  if (!confirm([question, ...warnings].join('\n\n'))) return;
  try {
    await apiFetch(`/dues/${p.dueId}`, { method: 'DELETE' });
    showFeedback(`Cuota de ${year} quitada.`);
    await load();
  } catch (err) {
    showError(err.message);
  }
}

body.addEventListener('click', (event) => {
  const removeButton = event.target.closest('button[data-remove-due]');
  if (removeButton) {
    removeDue(removeButton.dataset.removeDue);
    return;
  }
  const dueButton = event.target.closest('button[data-due]');
  const addButton = event.target.closest('button[data-add-license]');
  if (dueButton || addButton) {
    const login = (dueButton ?? addButton).dataset[dueButton ? 'due' : 'addLicense'];
    const who = personName(login);
    const year = Number(yearSelect.value);
    if (dueButton) {
      openDueDialog({ login, who, year, onSaved: load });
    } else {
      openAddLicenseDialog({
        login,
        who,
        types: licenseTypes(),
        licenses: licenses.filter((l) => l.user_login === login),
        year,
        onSaved: load,
      });
    }
    return;
  }
  const button = event.target.closest('button[data-manage]');
  if (!button) return;
  const l = licenses.find((x) => x.id === Number(button.dataset.manage));
  openLicenseDialog(l, { who: personName(l.user_login), onSaved: load });
});

yearSelect.addEventListener('change', load);
filterSelect.addEventListener('change', render);
peopleSearch.addEventListener('input', render);
await loadYears();
await load();
