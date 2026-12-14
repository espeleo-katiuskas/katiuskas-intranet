// The annual dues ("cuotas") of the year chosen on /cuotas: who has paid and who is still to pay.
// Registering a due is done from the transaction that pays it (/cuenta), so nothing here changes
// anything.
import { apiFetch, escapeHtml, formatDate, showError } from './api.js';
import { personName } from './licenses.js';

const body = document.getElementById('dues-body');
const summary = document.getElementById('dues-summary');
const filterSelect = document.getElementById('dues-filter');

let current = null; // the answer of GET /dues for the year shown

function personCell(login) {
  return `<a href="/socio?login=${encodeURIComponent(login)}">${escapeHtml(personName(login))}</a>`;
}

function render() {
  if (!current) return;
  const show = filterSelect.value;
  const rows = [];
  if (show !== 'unpaid') {
    for (const due of current.paid) {
      rows.push(`<tr>
        <td>${personCell(due.user_login)}</td>
        <td>${due.year}</td>
        <td class="nowrap">${due.paid_at ? formatDate(due.paid_at) : 'Pagada'}</td>
      </tr>`);
    }
  }
  if (show !== 'paid') {
    for (const owed of current.unpaid) {
      rows.push(`<tr>
        <td>${personCell(owed.user_login)}</td>
        <td>${current.year}</td>
        <td class="nowrap"><span class="badge">Por pagar</span></td>
      </tr>`);
    }
  }
  body.innerHTML = rows.length
    ? rows.join('')
    : '<tr><td colspan="3">No hay cuotas con este filtro.</td></tr>';
  summary.textContent = `${current.paid.length} pagadas, ${current.unpaid.length} por pagar.`;
}

// The years that have dues, to be offered with the others.
export async function dueYears() {
  const answer = await apiFetch('/dues');
  return answer.years;
}

export async function loadDues(year) {
  try {
    current = { ...(await apiFetch(`/dues?year=${year}`)), year };
    render();
  } catch (err) {
    showError(err.message);
  }
}

filterSelect.addEventListener('change', render);
