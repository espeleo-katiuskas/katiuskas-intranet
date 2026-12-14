// What the pages that handle federative licenses share (/licencias and a person's history on
// /socio): how the state of a license reads, and the two dialogs that change it — when it was
// processed and delivered, and which transaction paid it. The dialogs are built here, once, the
// first time they are opened, so no page has to carry their markup.
import { apiFetch, escapeHtml, formatCurrency, showError, showFeedback } from './api.js';
import { initModal, openModal } from './modal.js';

// "pagada, tramitada, por entregar": the three things a license of the club goes through, which are
// recorded apart. A license the club did not collect and that is already done says nothing.
export function licenseStatusText(l) {
  if (l.price == null && !l.paid && l.processed_on && l.delivered_on) return '';
  const parts = [];
  if (l.paid) parts.push('pagada');
  else if (l.price != null) parts.push(`por pagar ${formatCurrency(l.price)}`);
  parts.push(l.processed_on ? 'tramitada' : 'por tramitar');
  if (l.processed_on) parts.push(l.delivered_on ? 'entregada' : 'por entregar');
  return parts.join(', ');
}

const dialogs = {};

function build(id, title, bodyHtml) {
  const dialog = document.createElement('dialog');
  dialog.id = id;
  dialog.className = 'panel modal';
  dialog.innerHTML = `
    <button type="button" class="modal-close" data-modal-close aria-label="Cerrar">&times;</button>
    <h3>${title}</h3>
    <p class="hint" data-license></p>
    ${bodyHtml}
    <div class="panel-actions">
      <button type="button" class="btn btn-primary btn-small" data-save>Guardar</button>
      <button type="button" class="btn btn-secondary btn-small" data-modal-close>Cancelar</button>
    </div>`;
  document.body.append(dialog);
  initModal(dialog);
  return dialog;
}

function dialogFor(key, id, title, bodyHtml) {
  if (!dialogs[key]) dialogs[key] = build(id, title, bodyHtml);
  return dialogs[key];
}

function describe(dialog, l, who) {
  dialog.querySelector('[data-license]').textContent =
    `${who ? `${who} — ` : ''}${l.type}, ${l.year}.`;
}

// A request goes through the club when its type is processed there: "por tramitar" until the
// licence is asked for, and "por entregar" until it reaches the person. Both dates are optional,
// and clearing one is leaving it empty.
export function openLicenseProgressDialog(license, { who = '', onSaved } = {}) {
  const dialog = dialogFor(
    'progress',
    'license-progress-dialog',
    'Tramitación y entrega',
    `<div class="field-grid">
        <div class="field">
          <label for="lp-processed">Tramitada el</label>
          <input id="lp-processed" type="date">
          <button type="button" class="btn btn-secondary btn-small" data-clear="lp-processed">Quitar</button>
        </div>
        <div class="field">
          <label for="lp-delivered">Entregada el</label>
          <input id="lp-delivered" type="date">
          <button type="button" class="btn btn-secondary btn-small" data-clear="lp-delivered">Quitar</button>
        </div>
      </div>
      <p class="hint">Una licencia no se puede entregar antes de tramitarla. «Quitar» deja la fecha
        vacía, como si todavía no hubiera pasado; al quitar la de tramitada se quita también la de
        entregada.</p>`,
  );
  dialog.onclick = (event) => {
    const clear = event.target.closest('button[data-clear]');
    if (!clear) return;
    dialog.querySelector(`#${clear.dataset.clear}`).value = '';
    if (clear.dataset.clear === 'lp-processed') dialog.querySelector('#lp-delivered').value = '';
  };
  describe(dialog, license, who);
  dialog.querySelector('#lp-processed').value = license.processed_on?.slice(0, 10) ?? '';
  dialog.querySelector('#lp-delivered').value = license.delivered_on?.slice(0, 10) ?? '';
  const save = dialog.querySelector('[data-save]');
  save.onclick = async () => {
    save.disabled = true;
    try {
      await apiFetch(`/licenses/${license.id}/progress`, {
        method: 'PUT',
        body: JSON.stringify({
          processed_on: dialog.querySelector('#lp-processed').value || null,
          delivered_on: dialog.querySelector('#lp-delivered').value || null,
        }),
      });
      showFeedback('Licencia actualizada.');
      dialog.close();
      await onSaved?.();
    } catch (err) {
      showError(err.message);
    } finally {
      save.disabled = false;
    }
  };
  openModal(dialog);
}

// Paying is recorded in the accounting, as the payment of a distribution is: the dialog asks for the
// asset account (caja, banco…) the money went into and the day, and the API writes the transaction
// (the price going into that account and out of the one that accepts licenses, which is asked for
// only if there are several). A payment that is already in the accounting is attached to the license
// from its transaction in Contabilidad instead. "Quitar el pago" takes it back and leaves the
// transaction where it is.
const LAST_ACCOUNT_KEY = 'katiuskas:license-account';
let accounts = null;

async function loadAccounts() {
  if (accounts) return accounts;
  const all = await apiFetch('/accounts');
  const groups = new Set(all.map((a) => a.parent_id));
  const leaves = all.filter((a) => !a.hidden && !groups.has(a.id));
  accounts = {
    assets: leaves.filter((a) => a.effective_type === 'asset'),
    licenses: leaves.filter((a) => a.allows_licenses && a.effective_type === 'income'),
  };
  return accounts;
}

function options(list, selected) {
  return list
    .map(
      (a) =>
        `<option value="${a.id}"${String(a.id) === selected ? ' selected' : ''}>${escapeHtml(a.name)}</option>`,
    )
    .join('');
}

export async function openLicensePaymentDialog(license, { who = '', onSaved } = {}) {
  const dialog = dialogFor(
    'payment',
    'license-payment-dialog',
    'Pago de la licencia',
    `<p data-price></p>
    <div data-record>
      <div class="field-grid">
        <div class="field">
          <label for="lpay-account">Cuenta en la que se ingresa</label>
          <select id="lpay-account"></select>
        </div>
        <div class="field">
          <label for="lpay-date">Fecha del cobro</label>
          <input id="lpay-date" type="date">
        </div>
        <div class="field" data-income-field hidden>
          <label for="lpay-income">Cuenta de ingresos</label>
          <select id="lpay-income"></select>
        </div>
      </div>
      <p class="hint" data-record-hint>Se anota en Contabilidad una transacción con el precio de la
        licencia. Si el cobro ya está anotado, asigna la licencia desde esa transacción, en
        Contabilidad.</p>
    </div>
    <p data-paid hidden>Pagada. Quitar el pago deja la transacción en Contabilidad, que se puede
      borrar allí.</p>
    <p><button type="button" class="btn btn-danger btn-small" data-unpay>Quitar el pago</button></p>`,
  );
  describe(dialog, license, who);
  dialog.querySelector('[data-price]').innerHTML =
    license.price == null
      ? 'Esta licencia no tiene precio.'
      : `Precio: <strong>${escapeHtml(formatCurrency(license.price))}</strong>.`;
  const save = dialog.querySelector('[data-save]');
  const unpay = dialog.querySelector('[data-unpay]');
  const record = dialog.querySelector('[data-record]');
  record.hidden = license.paid;
  save.textContent = 'Registrar el cobro';
  save.hidden = license.paid;
  unpay.hidden = !license.paid;
  dialog.querySelector('[data-paid]').hidden = !license.paid;

  if (!license.paid) {
    let found;
    try {
      found = await loadAccounts();
    } catch (err) {
      showError(err.message);
      return;
    }
    let remembered = null;
    try {
      remembered = localStorage.getItem(LAST_ACCOUNT_KEY);
    } catch {
      // no storage: nothing is remembered
    }
    dialog.querySelector('#lpay-account').innerHTML = options(found.assets, remembered);
    dialog.querySelector('#lpay-date').value = new Date().toLocaleDateString('sv-SE');
    dialog.querySelector('#lpay-income').innerHTML = options(found.licenses);
    dialog.querySelector('[data-income-field]').hidden = found.licenses.length < 2;
    const missing = found.assets.length === 0 || found.licenses.length === 0;
    save.disabled = missing;
    if (found.licenses.length === 0) {
      dialog.querySelector('[data-record-hint]').textContent =
        'No hay ninguna cuenta de ingresos marcada para licencias: se marca al editar la cuenta, en Contabilidad.';
    } else if (found.assets.length === 0) {
      dialog.querySelector('[data-record-hint]').textContent =
        'No hay ninguna cuenta de tipo activo en la que ingresar el cobro.';
    }
  }

  async function send(method, body) {
    save.disabled = true;
    unpay.disabled = true;
    try {
      await apiFetch(`/licenses/${license.id}/payment`, { method, body });
      showFeedback('Licencia actualizada.');
      dialog.close();
      await onSaved?.();
    } catch (err) {
      showError(err.message);
    } finally {
      save.disabled = false;
      unpay.disabled = false;
    }
  }
  save.onclick = () => {
    const account = dialog.querySelector('#lpay-account').value;
    try {
      localStorage.setItem(LAST_ACCOUNT_KEY, account);
    } catch {
      // no storage: nothing is remembered
    }
    const incomeField = dialog.querySelector('[data-income-field]');
    send(
      'PUT',
      JSON.stringify({
        account_id: Number(account),
        income_account_id: incomeField.hidden
          ? null
          : Number(dialog.querySelector('#lpay-income').value),
        occurred_on: dialog.querySelector('#lpay-date').value || null,
      }),
    );
  };
  unpay.onclick = () => {
    if (confirm('¿Quitar el pago de esta licencia? La transacción se queda donde está.')) {
      send('DELETE');
    }
  };
  openModal(dialog);
}
