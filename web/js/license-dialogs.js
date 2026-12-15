// What the pages that handle federative licenses share (/cuotas and a person's history on
// /socio): how the state of a license reads, and the one dialog that manages it — its payment, when
// it was processed and delivered, and deleting it. The dialog is built here, once, the first time
// it is opened, so no page has to carry its markup.
import {
  apiFetch,
  escapeHtml,
  formatCurrency,
  formatDate,
  showError,
  showFeedback,
} from './api.js';
import { transactionAnchor } from './account-tree.js';
import { initModal, openModal } from './modal.js';
import {
  accountOptions,
  loadPaymentAccounts,
  rememberAccount,
  rememberedAccount,
} from './payment-accounts.js';

// "pagada, tramitada, por entregar": the three things a license of the club goes through, which are
// recorded apart. A license of a type the club does not process has none of them (one date, when
// it was obtained) and says nothing.
export function licenseStatusText(l) {
  if (!l.club_processed && l.price == null && !l.paid) return '';
  const parts = [];
  if (l.paid) parts.push('pagada');
  else if (l.price != null) parts.push(`por pagar ${formatCurrency(l.price)}`);
  parts.push(l.processed_on ? 'tramitada' : 'por tramitar');
  if (l.processed_on && l.club_processed) parts.push(l.delivered_on ? 'entregada' : 'por entregar');
  return parts.join(', ');
}

const LAST_ACCOUNT_KEY = 'katiuskas:license-account';

let dialog = null;

function build() {
  const el = document.createElement('dialog');
  el.id = 'license-dialog';
  el.className = 'panel modal';
  el.innerHTML = `
    <button type="button" class="modal-close" data-modal-close aria-label="Cerrar">&times;</button>
    <h3>Gestionar licencia</h3>
    <p class="hint" data-license></p>
    <h4>Pago</h4>
    <p data-payment-state></p>
    <p data-unpay-row><button type="button" class="btn btn-danger btn-small" data-unpay>Quitar el pago</button></p>
    <div data-record-block>
      <label class="checkbox-label" for="lic-record"><input id="lic-record" type="checkbox"> Registrar el cobro al guardar</label>
      <div data-record hidden>
        <div class="field-grid">
          <div class="field">
            <label for="lic-account">Cuenta en la que se ingresa</label>
            <select id="lic-account"></select>
          </div>
          <div class="field">
            <label for="lic-paid-on">Fecha del cobro</label>
            <input id="lic-paid-on" type="date">
          </div>
          <div class="field" data-income-field hidden>
            <label for="lic-income">Cuenta de ingresos</label>
            <select id="lic-income"></select>
          </div>
        </div>
        <p class="hint" data-record-hint>Se anota en Contabilidad una transacción con el precio de la
          licencia. Si el cobro ya está anotado, asigna la licencia desde esa transacción, en
          Contabilidad.</p>
      </div>
    </div>
    <h4>Tramitación y entrega</h4>
    <div class="field-grid">
      <div class="field">
        <label for="lic-processed">Tramitada el</label>
        <input id="lic-processed" type="date">
        <button type="button" class="btn btn-secondary btn-small" data-clear="lic-processed">Quitar</button>
      </div>
      <div class="field" data-delivered-field>
        <label for="lic-delivered">Entregada el</label>
        <input id="lic-delivered" type="date">
        <button type="button" class="btn btn-secondary btn-small" data-clear="lic-delivered">Quitar</button>
      </div>
    </div>
    <p class="hint" data-club-hint>Una licencia no se puede entregar antes de tramitarla, ni
      tramitarla antes de pagarla. «Quitar» deja la fecha vacía, como si todavía no hubiera pasado;
      al quitar la de tramitada se quita también la de entregada.</p>
    <p class="hint" data-other-hint hidden>El club no tramita este tipo de licencia: solo tiene la
      fecha en que se obtuvo, y no se entrega.</p>
    <p><button type="button" class="btn btn-danger btn-small" data-delete>Eliminar la licencia</button></p>
    <div class="panel-actions">
      <button type="button" class="btn btn-primary btn-small" data-save>Guardar</button>
      <button type="button" class="btn btn-secondary btn-small" data-modal-close>Cancelar</button>
    </div>`;
  document.body.append(el);
  initModal(el);
  return el;
}

// The one dialog of a license: its payment (seen, recorded in the accounting as the payment of a
// distribution is, or taken back, which leaves the transaction where it is), the day it was
// processed and the day it was delivered (`PUT /licenses/{id}/progress`; an empty date is "not
// yet"; a license of a type the club does not process has no delivery), and deleting it. "Guardar"
// records the payment if it was asked for and then the dates if they changed; taking the payment
// back and deleting the license are done at once, after asking.
export async function openLicenseDialog(license, { who = '', onSaved } = {}) {
  dialog ??= build();
  const q = (selector) => dialog.querySelector(selector);
  q('[data-license]').textContent = `${who ? `${who} — ` : ''}${license.type}, ${license.year}.`;

  const priced = license.price != null;
  q('[data-payment-state]').innerHTML = license.paid
    ? `${transactionAnchor(license.transaction_id, 'Pagada')}${license.paid_on ? ` el ${escapeHtml(formatDate(license.paid_on))}` : ''}${priced ? ` (${escapeHtml(formatCurrency(license.price))})` : ''}. Quitar el pago deja la transacción en Contabilidad, que se puede borrar allí.`
    : priced
      ? `Por pagar: <strong>${escapeHtml(formatCurrency(license.price))}</strong>.`
      : 'Esta licencia no tiene precio: el club no la cobra.';
  q('[data-unpay-row]').hidden = !license.paid;
  q('[data-record-block]').hidden = license.paid || !priced;
  const record = q('#lic-record');
  record.checked = false;
  q('[data-record]').hidden = true;
  record.onchange = () => {
    q('[data-record]').hidden = !record.checked;
  };

  const processed = q('#lic-processed');
  const delivered = q('#lic-delivered');
  processed.value = license.processed_on?.slice(0, 10) ?? '';
  delivered.value = license.delivered_on?.slice(0, 10) ?? '';
  q('[data-delivered-field]').hidden = !license.club_processed;
  q('[data-club-hint]').hidden = !license.club_processed;
  q('[data-other-hint]').hidden = license.club_processed;
  dialog.onclick = (event) => {
    const clear = event.target.closest('button[data-clear]');
    if (!clear) return;
    q(`#${clear.dataset.clear}`).value = '';
    if (clear.dataset.clear === 'lic-processed') delivered.value = '';
  };

  const save = q('[data-save]');
  save.disabled = false;
  if (!license.paid && priced) {
    let found;
    try {
      found = await loadPaymentAccounts();
    } catch (err) {
      showError(err.message);
      return;
    }
    q('#lic-account').innerHTML = accountOptions(found.assets, rememberedAccount(LAST_ACCOUNT_KEY));
    q('#lic-paid-on').value = new Date().toLocaleDateString('sv-SE');
    q('#lic-income').innerHTML = accountOptions(found.licenses);
    q('[data-income-field]').hidden = found.licenses.length < 2;
    const hint = q('[data-record-hint]');
    if (found.licenses.length === 0) {
      hint.textContent =
        'No hay ninguna cuenta de ingresos marcada para licencias: se marca al editar la cuenta, en Contabilidad.';
      record.disabled = true;
    } else if (found.assets.length === 0) {
      hint.textContent = 'No hay ninguna cuenta de tipo activo en la que ingresar el cobro.';
      record.disabled = true;
    } else {
      record.disabled = false;
    }
  }

  // Runs what the buttons ask for, one request after another, and reloads the page's data.
  async function run(done) {
    const buttons = dialog.querySelectorAll(
      'button[data-save], button[data-unpay], button[data-delete]',
    );
    for (const b of buttons) b.disabled = true;
    try {
      await done();
      showFeedback('Licencia actualizada.');
      dialog.close();
      await onSaved?.();
    } catch (err) {
      showError(err.message);
    } finally {
      for (const b of buttons) b.disabled = false;
    }
  }

  save.onclick = () =>
    run(async () => {
      if (record.checked) {
        const account = q('#lic-account').value;
        rememberAccount(LAST_ACCOUNT_KEY, account);
        await apiFetch(`/licenses/${license.id}/payment`, {
          method: 'PUT',
          body: JSON.stringify({
            account_id: Number(account),
            income_account_id: q('[data-income-field]').hidden
              ? null
              : Number(q('#lic-income').value),
            occurred_on: q('#lic-paid-on').value || null,
          }),
        });
      }
      const processedOn = processed.value || null;
      const deliveredOn = license.club_processed ? delivered.value || null : null;
      if (
        processedOn !== (license.processed_on?.slice(0, 10) ?? null) ||
        deliveredOn !== (license.delivered_on?.slice(0, 10) ?? null)
      ) {
        await apiFetch(`/licenses/${license.id}/progress`, {
          method: 'PUT',
          body: JSON.stringify({ processed_on: processedOn, delivered_on: deliveredOn }),
        });
      }
    });
  q('[data-unpay]').onclick = () => {
    if (confirm('¿Quitar el pago de esta licencia? La transacción se queda donde está.')) {
      run(() => apiFetch(`/licenses/${license.id}/payment`, { method: 'DELETE' }));
    }
  };
  q('[data-delete]').onclick = () => {
    if (confirm('¿Eliminar esta licencia por completo? No se puede deshacer.')) {
      run(() => apiFetch(`/licenses/${license.id}`, { method: 'DELETE' }));
    }
  };
  openModal(dialog);
}
