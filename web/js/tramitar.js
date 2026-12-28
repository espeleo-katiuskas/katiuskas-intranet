// /tramitar: what the federation's application asks for each license that is paid and not processed
// yet, in the order it asks, with a button that copies each value. The licenses come from
// GET /licenses?year= and the data of the people from GET /users. Admin and board read; an admin
// also marks each license as processed from its row.
import { apiFetch, escapeHtml, hasAnyRole, showError, showFeedback } from './api.js';
import { initPage } from './layout.js';

const user = await initPage({ requireAnyRole: ['admin', 'board'] });
const isAdmin = hasAnyRole(user, ['admin']);

const yearSelect = document.getElementById('year-select');
const body = document.getElementById('processing-body');
const summary = document.getElementById('summary');

let names = new Map(); // license id -> the name of its person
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

// Under the type, in the first column, so that it is in sight without scrolling the table sideways.
function processedButton(license) {
  if (!isAdmin) return '';
  return `<button type="button" class="btn btn-primary btn-small mark-processed" data-processed="${license.id}">Marcar tramitada</button>`;
}

function rowHtml(license, person) {
  return `<tr>${[
    cell(license.type).replace('</td>', `${processedButton(license)}</td>`),
    cell(person.national_id),
    cell(person.last_name),
    cell(person.first_name),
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
    names = new Map(pending.map(([l, p]) => [l.id, `${p.first_name} ${p.last_name}`]));
    body.innerHTML = pending.length
      ? pending.map(([l, p]) => rowHtml(l, p)).join('')
      : `<tr><td colspan="${COLUMNS}">No hay ninguna licencia pagada y sin tramitar.</td></tr>`;
    summary.textContent = `${pending.length} ${pending.length === 1 ? 'licencia' : 'licencias'} por tramitar.`;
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

// Processed today. It asks first, naming the person, since the row leaves the list.
async function markProcessed(button) {
  const id = Number(button.dataset.processed);
  const who = names.get(id);
  if (!confirm(`¿Marcar como tramitada hoy la licencia de ${who}?`)) return;
  button.disabled = true;
  try {
    await apiFetch(`/licenses/${id}/progress`, {
      method: 'PUT',
      body: JSON.stringify({
        processed_on: new Date().toLocaleDateString('sv-SE'),
        delivered_on: null,
      }),
    });
    showFeedback(`Licencia de ${who} marcada como tramitada.`);
    await load();
  } catch (err) {
    button.disabled = false;
    showError(err.message);
  }
}

body.addEventListener('click', async (event) => {
  const processed = event.target.closest('button[data-processed]');
  if (processed) {
    await markProcessed(processed);
    return;
  }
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
  history.replaceState(null, '', `?year=${yearSelect.value}`);
  load();
});
loadYears();
await load();
