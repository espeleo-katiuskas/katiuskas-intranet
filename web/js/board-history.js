import {
  apiFetch,
  escapeHtml,
  formatDate,
  hasAnyRole,
  personPickerLabeler,
  positionLabels,
  renderPickerOptions,
  resolvePickerId,
  showError,
  showFeedback,
} from './api.js';
import { initPage } from './layout.js';
import { initModal, openModal } from './modal.js';

// Every change there has been on the Junta Directiva, newest first: each term of GET
// /board-members/history is two events, when the person enters the position and its last day (if it
// has ended), put in order by date and grouped by year.
const viewer = await initPage();
// Only an admin changes who is on the board (the buttons are not drawn for anybody else).
const isAdmin = hasAnyRole(viewer, ['admin']);
// A person's page is only open to admin and board: for anybody else the name is plain text.
const canOpenPeople = hasAnyRole(viewer, ['admin', 'board']);

const container = document.getElementById('board-history');

function personName(term) {
  const name = escapeHtml(`${term.first_name} ${term.last_name}`);
  return canOpenPeople
    ? `<a href="/socio?login=${encodeURIComponent(term.user_login)}">${name}</a>`
    : name;
}

// The events of a list of terms, newest first. On one day an entry comes before a last day, as it
// reads in the order of time when the list is looked at from the bottom up.
function eventsOf(terms) {
  const events = [];
  for (const term of terms) {
    events.push({ date: term.start_date.slice(0, 10), kind: 'start', term });
    if (term.end_date) events.push({ date: term.end_date.slice(0, 10), kind: 'end', term });
  }
  const order = { start: 0, end: 1 };
  return events.sort((a, b) => b.date.localeCompare(a.date) || order[a.kind] - order[b.kind]);
}

let termsById = {};

// "Editar" is on both lines of a term (its entry and its last day, which are two dates of the same
// row); "Borrar" removes the whole term, so it is only on the entry.
function actionsOf(event) {
  if (!isAdmin) return '';
  const id = event.term.id;
  return `<span class="row-actions">
      <button type="button" class="btn btn-secondary btn-small" data-edit-term="${id}">Editar</button>
      ${event.kind === 'start' ? `<button type="button" class="btn btn-danger btn-small" data-delete-term="${id}" title="Elimina el cargo del histórico, como si nunca hubiera existido">Borrar</button>` : ''}
    </span>`;
}

function renderEvent(event) {
  const position = escapeHtml(positionLabels[event.term.position] ?? event.term.position);
  const text =
    event.kind === 'start'
      ? `${personName(event.term)} entra como <strong>${position}</strong>`
      : `Último día de ${personName(event.term)} como <strong>${position}</strong>`;
  return `
    <div class="detail-row participant-row">
      <span class="nowrap">${formatDate(event.date)}</span>
      <span>${text}</span>
      ${actionsOf(event)}
    </div>`;
}

const POSITION_ORDER = ['president', 'vice_president', 'secretary', 'treasurer', 'member_at_large'];

// Who is on the board today, in the order of the positions, with the same buttons as the history
// (here a line is a whole term, so "Editar" and "Borrar" are both on it).
function currentBoardHtml(terms) {
  const today = new Date().toLocaleDateString('sv-SE');
  const current = terms
    .filter(
      (t) =>
        t.start_date.slice(0, 10) <= today && (!t.end_date || t.end_date.slice(0, 10) >= today),
    )
    .sort(
      (a, b) =>
        POSITION_ORDER.indexOf(a.position) - POSITION_ORDER.indexOf(b.position) ||
        `${a.first_name} ${a.last_name}`.localeCompare(`${b.first_name} ${b.last_name}`, 'es'),
    );
  const rows = current
    .map((term) => {
      const position = escapeHtml(positionLabels[term.position] ?? term.position);
      const actions = isAdmin
        ? `<span class="row-actions">
      <button type="button" class="btn btn-secondary btn-small" data-edit-term="${term.id}">Editar</button>
      <button type="button" class="btn btn-danger btn-small" data-delete-term="${term.id}" title="Elimina el cargo del histórico, como si nunca hubiera existido">Borrar</button>
    </span>`
        : '';
      return `
    <div class="detail-row participant-row">
      <span class="nowrap"><strong>${position}</strong></span>
      <span>${personName(term)} <span class="muted">desde el ${formatDate(term.start_date)}</span></span>
      ${actions}
    </div>`;
    })
    .join('');
  const hint = isAdmin
    ? '<p class="hint">Para que alguien deje la junta, usa «Editar» y pon su último día. «Borrar» elimina el cargo del histórico, como si esa persona nunca hubiera sido miembro.</p>'
    : '';
  return `<h2>Junta Directiva actual</h2>${hint}${
    rows
      ? `<div class="detail-list">${rows}</div>`
      : '<p>Ahora mismo no hay nadie en la Junta Directiva.</p>'
  }<h2>Histórico</h2>`;
}

function render(terms) {
  termsById = Object.fromEntries(terms.map((t) => [t.id, t]));
  const current = currentBoardHtml(terms);
  if (terms.length === 0) {
    container.innerHTML = `${current}<p>Todavía no hay ningún cambio en la Junta Directiva.</p>`;
    return;
  }
  const byYear = new Map();
  for (const event of eventsOf(terms)) {
    const year = event.date.slice(0, 4);
    if (!byYear.has(year)) byYear.set(year, []);
    byYear.get(year).push(event);
  }
  container.innerHTML =
    current +
    [...byYear]
      .map(
        ([year, events]) =>
          `<h3>${year}</h3><div class="detail-list">${events.map(renderEvent).join('')}</div>`,
      )
      .join('');
}

async function load() {
  try {
    render(await apiFetch('/board-members/history'));
  } catch (err) {
    container.innerHTML = '<p>No se pudo cargar el histórico.</p>';
    showError(err.message);
  }
}

// ---- Adding, editing and deleting a term (admin) ----
const dialog = document.getElementById('term-dialog');
const personInput = document.getElementById('term-person');
const positionSelect = document.getElementById('term-position');
const startInput = document.getElementById('term-start');
const endInput = document.getElementById('term-end');
const saveButton = document.getElementById('term-save');
let editingId = null; // null while adding
let personEntries = [];

async function loadPeople() {
  try {
    const directory = await apiFetch('/users/directory');
    const labelOf = personPickerLabeler(directory);
    personEntries = directory
      .slice()
      .sort((a, b) =>
        `${a.first_name} ${a.last_name}`.localeCompare(`${b.first_name} ${b.last_name}`, 'es'),
      )
      .map((p) => ({ id: p.login, label: labelOf(p) }));
    document.getElementById('term-person-options').innerHTML = renderPickerOptions(personEntries);
  } catch {
    personEntries = [];
  }
}

function openTermDialog(term) {
  editingId = term?.id ?? null;
  document.getElementById('term-title').textContent = term
    ? `Editar cargo de ${term.first_name} ${term.last_name}`
    : 'Nuevo miembro de la Junta Directiva';
  document.getElementById('term-person-field').hidden = Boolean(term);
  personInput.value = '';
  positionSelect.value = term?.position ?? 'member_at_large';
  startInput.value = term?.start_date.slice(0, 10) ?? new Date().toLocaleDateString('sv-SE');
  endInput.value = term?.end_date?.slice(0, 10) ?? '';
  openModal(dialog);
}

if (isAdmin) {
  initModal(dialog);
  loadPeople();
  document.getElementById('add-term').addEventListener('click', () => openTermDialog(null));

  saveButton.addEventListener('click', async () => {
    const body = {
      position: positionSelect.value,
      start_date: startInput.value,
      end_date: endInput.value || null,
    };
    if (!body.start_date) {
      showError('Indica la fecha de inicio en la Junta Directiva.');
      return;
    }
    if (body.end_date && body.end_date < body.start_date) {
      showError('El último día no puede ser anterior al de inicio.');
      return;
    }
    let path = `/board-members/${editingId}`;
    if (editingId === null) {
      const login = resolvePickerId(personEntries, personInput.value);
      if (!login) {
        showError('Elige a la persona de la lista.');
        return;
      }
      path = `/users/${encodeURIComponent(login)}/board-members`;
    }
    saveButton.disabled = true;
    try {
      await apiFetch(path, {
        method: editingId === null ? 'POST' : 'PUT',
        body: JSON.stringify(body),
      });
      showFeedback(editingId === null ? 'Miembro añadido.' : 'Cargo actualizado.');
      dialog.close();
      await load();
    } catch (err) {
      showError(err.message);
    } finally {
      saveButton.disabled = false;
    }
  });

  container.addEventListener('click', async (event) => {
    const edit = event.target.closest('button[data-edit-term]');
    if (edit) {
      openTermDialog(termsById[Number(edit.dataset.editTerm)]);
      return;
    }
    const del = event.target.closest('button[data-delete-term]');
    if (!del) return;
    const term = termsById[Number(del.dataset.deleteTerm)];
    const position = positionLabels[term.position] ?? term.position;
    if (
      !confirm(
        `¿Borrar del histórico el cargo de ${position} de ${term.first_name} ${term.last_name}? Se elimina por completo, como si nunca hubiera sido miembro de la junta con ese cargo. Si solo ha dejado la junta, cancela y usa «Editar» para poner su último día.`,
      )
    )
      return;
    del.disabled = true;
    try {
      await apiFetch(`/board-members/${term.id}`, { method: 'DELETE' });
      showFeedback('Cargo borrado.');
      await load();
    } catch (err) {
      del.disabled = false;
      showError(err.message);
    }
  });
}

await load();
