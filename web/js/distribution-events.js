import {
  apiFetch,
  escapeHtml,
  formatCurrency,
  isNotFound,
  showError,
  showNotFound,
} from './api.js';
import { transactionAnchor } from './account-tree.js';
import { compactNumbers, formatDateTime, nothingToAsk } from './distribution-common.js';

// The history of one distribution, newest first: what was asked for, paid and handed out. It is a
// section of /reparto-gestion; what is returned has `reload()`. The payments, with their amounts,
// are only for admin and board.
export async function initEvents({ base, distribution, canSeeMoney, canOpenPeople }) {
  const PAGE_SIZE = 50;
  const list = document.getElementById('events-list');
  const moreButton = document.getElementById('load-more');
  const kindFilter = document.getElementById('filter-kind');
  const fromFilter = document.getElementById('filter-from');
  const toFilter = document.getElementById('filter-to');
  const columns = canSeeMoney ? 7 : 5;

  let offset = 0;
  // Only the answer to the last thing asked is drawn: the filters can change faster than it comes.
  let asked = 0;

  // "Mostrar" only offers what the distribution can have: no orders when there is nothing for the
  // members to ask, and no payments when everything is free. The options are taken out, not hidden:
  // not every phone hides an <option>.
  const kindOptions = [...kindFilter.options];
  function offer(d) {
    const priced = d.price > 0 || (d.extra_price ?? 0) > 0 || d.articles.some((a) => a.price > 0);
    const impossible = { order: nothingToAsk(d), payment: !priced };
    const chosen = kindFilter.value;
    kindFilter.replaceChildren(...kindOptions.filter((option) => !impossible[option.value]));
    kindFilter.value = impossible[chosen] ? '' : chosen;
  }

  // "−5,00 €" for what was taken off, "5,00 €" for what was paid.
  function signedCurrency(amount) {
    return amount < 0 ? `−${formatCurrency(-amount)}` : formatCurrency(amount);
  }

  function person(login, name) {
    return canOpenPeople
      ? `<a href="/socio?login=${encodeURIComponent(login)}">${escapeHtml(name)}</a>`
      : escapeHtml(name);
  }

  function kind(e) {
    if (e.kind === 'order') return 'Pedido';
    if (e.kind === 'payment') {
      return e.quantity < 0 ? '<span class="badge">Pago retirado</span>' : 'Pago';
    }
    return e.quantity < 0 ? '<span class="badge">Entrega deshecha</span>' : 'Entrega';
  }

  // How many and of what, with what was chosen and the numbers (consecutive ones as a range), and
  // who got it when it was not the person whose order it is.
  function what(e) {
    const choices = Object.entries(e.choices ?? {})
      .map(([name, value]) => `${name}: ${value}`)
      .join(', ');
    let text = escapeHtml(`${Math.abs(e.quantity)} × ${e.description}`);
    if (choices) text += ` — ${escapeHtml(choices)}`;
    if (e.identifiers.length) text += ` (${escapeHtml(compactNumbers(e.identifiers))})`;
    if (e.picked_up_by_login && e.picked_up_by_login !== e.beneficiary_login) {
      text += `<br><span class="hint">Recogido por ${escapeHtml(e.picked_up_by_name)}</span>`;
    }
    return text;
  }

  function row(e) {
    const date = escapeHtml(formatDateTime(e.occurred_at));
    const money = canSeeMoney
      ? `<td class="balance-cell" data-label="Importe">${e.amount == null ? '' : signedCurrency(e.amount)}</td>
    <td class="balance-cell" data-label="Acumulado">${e.total_after == null ? '' : formatCurrency(e.total_after)}</td>`
      : '';
    return `<tr>
    <td class="nowrap" data-label="Fecha">${e.transaction_id ? transactionAnchor(e.transaction_id, date) : date}</td>
    <td data-label="Evento">${kind(e)}</td>
    <td data-label="Socio">${person(e.beneficiary_login, e.beneficiary_name)}</td>
    <td data-label="Qué">${what(e)}</td>
    <td data-label="Apuntado por">${escapeHtml(e.recorded_by_name)}</td>
    ${money}
  </tr>`;
  }

  const message = (text) => `<tr><td colspan="${columns}">${text}</td></tr>`;

  // The newest PAGE_SIZE, and more on request; it asks for one more than a page just to know
  // whether there is another.
  async function load({ more = false } = {}) {
    if (!more) offset = 0;
    const params = new URLSearchParams({ limit: PAGE_SIZE + 1, offset });
    if (kindFilter.value) params.set('kind', kindFilter.value);
    if (fromFilter.value) params.set('from', fromFilter.value);
    if (toFilter.value) params.set('to', toFilter.value);
    asked += 1;
    const mine = asked;
    try {
      const events = await apiFetch(`${base}/events?${params}`);
      if (mine !== asked) return;
      const page = events.slice(0, PAGE_SIZE);
      const rows = page.map(row).join('');
      if (more) list.insertAdjacentHTML('beforeend', rows);
      else list.innerHTML = rows || message('No hay nada con ese filtro.');
      offset += page.length;
      // The API gives at most 100, so one more than a page always fits.
      moreButton.hidden = events.length <= PAGE_SIZE;
    } catch (err) {
      if (isNotFound(err)) {
        showNotFound();
        return;
      }
      list.innerHTML = message('No se pudieron cargar los eventos.');
      showError(err.message);
    }
  }

  for (const field of [kindFilter, fromFilter, toFilter]) {
    field.addEventListener('change', () => load());
  }
  moreButton.addEventListener('click', () => load({ more: true }));

  offer(distribution);
  await load();
  // With the distribution when it has changed, without it when only its events have.
  return {
    reload: (changed) => {
      if (changed) offer(changed);
      return load();
    },
  };
}
