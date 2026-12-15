// "Cuota": records the annual due of a person, together with its payment in the accounting (the
// amount into the asset account the money went into, out of the income account that accepts dues:
// `POST /users/{login}/dues` with `account_id` and `amount`). The amount is proposed from the age
// the person turns that year (`GET /users/{login}/due-fee`) and can be changed; an amount of 0, as
// for a child, is recorded with no payment at all. For a person with no membership yet it also
// starts one, on the day of the payment. The dialog is built the first time it is opened.
import { ageVerb } from './age-verb.js';
import { apiFetch, formatCurrency, showError, showFeedback } from './api.js';
import { initModal, openModal } from './modal.js';
import {
  accountOptions,
  loadPaymentAccounts,
  rememberAccount,
  rememberedAccount,
} from './payment-accounts.js';

const LAST_ACCOUNT_KEY = 'katiuskas:due-account';

let dialog = null;

function build() {
  const el = document.createElement('dialog');
  el.id = 'due-dialog';
  el.className = 'panel modal';
  el.innerHTML = `
    <button type="button" class="modal-close" data-modal-close aria-label="Cerrar">&times;</button>
    <h3>Apuntar cuota anual</h3>
    <p class="hint" data-who></p>
    <p data-fee></p>
    <div class="field-grid">
      <div class="field">
        <label for="due-amount">Importe (€)</label>
        <input id="due-amount" type="number" min="0" step="0.01">
      </div>
      <div class="field" data-pay>
        <label for="due-date">Fecha del cobro</label>
        <input id="due-date" type="date">
      </div>
      <div class="field" data-pay>
        <label for="due-account">Cuenta en la que se ingresa</label>
        <select id="due-account"></select>
      </div>
      <div class="field" data-income-field hidden>
        <label for="due-income">Cuenta de ingresos</label>
        <select id="due-income"></select>
      </div>
    </div>
    <p class="hint" data-hint>Se anota en Contabilidad una transacción con el importe de la cuota.
      Si el cobro ya está anotado allí, regístrala desde esa transacción.</p>
    <div class="panel-actions">
      <button type="button" class="btn btn-primary btn-small" data-save>Apuntar cuota</button>
      <button type="button" class="btn btn-secondary btn-small" data-modal-close>Cancelar</button>
    </div>`;
  document.body.append(el);
  initModal(el);
  el.querySelector('#due-amount').addEventListener('input', syncFree);
  return el;
}

// An amount of 0 has nothing to collect: no date, account or income account to ask for.
function syncFree() {
  const raw = dialog.querySelector('#due-amount').value;
  const free = raw !== '' && Number(raw) === 0;
  for (const field of dialog.querySelectorAll('[data-pay]')) field.hidden = free;
  dialog.querySelector('[data-income-field]').hidden =
    free || dialog.querySelector('#due-income').options.length < 2;
  dialog.querySelector('[data-save]').textContent = free ? 'Apuntar sin cobro' : 'Apuntar cuota';
  dialog.querySelector('[data-hint]').hidden = free;
}

export async function openDueDialog({ login, who, year, onSaved }) {
  dialog ??= build();
  dialog.querySelector('[data-who]').textContent = `${who} — cuota de ${year}.`;
  const save = dialog.querySelector('[data-save]');
  let found;
  let fee;
  let person;
  try {
    [found, fee, person] = await Promise.all([
      loadPaymentAccounts(),
      apiFetch(`/users/${encodeURIComponent(login)}/due-fee?year=${year}`),
      // The birthday tells whether the age is reached already; the line reads without it too.
      apiFetch(`/users/${encodeURIComponent(login)}`).catch(() => null),
    ]);
  } catch (err) {
    showError(err.message);
    return;
  }
  dialog.querySelector('#due-account').innerHTML = accountOptions(
    found.assets,
    rememberedAccount(LAST_ACCOUNT_KEY),
  );
  dialog.querySelector('#due-income').innerHTML = accountOptions(found.dues);
  dialog.querySelector('#due-amount').value = fee.amount ?? '';
  const verb = ageVerb(year, person?.birth_date?.slice(5, 10) ?? null);
  const reached = `${verb[0].toUpperCase()}${verb.slice(1)} ${fee.age} años en ${year}`;
  dialog.querySelector('[data-fee]').textContent =
    fee.amount == null
      ? `${reached} y ninguna franja de edad tiene cuota: indica el importe.`
      : `${reached}: la cuota habitual es de ${formatCurrency(fee.amount)}.`;
  dialog.querySelector('#due-date').value = new Date().toLocaleDateString('sv-SE');
  const hint = dialog.querySelector('[data-hint]');
  syncFree();
  const noAccounts = found.assets.length === 0 || found.dues.length === 0;
  save.disabled = noAccounts && Number(dialog.querySelector('#due-amount').value) !== 0;
  if (found.dues.length === 0) {
    hint.textContent =
      'No hay ninguna cuenta de ingresos marcada para cuotas: se marca al editar la cuenta, en Contabilidad.';
  } else if (found.assets.length === 0) {
    hint.textContent = 'No hay ninguna cuenta de tipo activo en la que ingresar el cobro.';
  }

  save.onclick = async () => {
    const amount = Number(dialog.querySelector('#due-amount').value);
    if (dialog.querySelector('#due-amount').value === '' || !(amount >= 0)) {
      showError('Indica el importe de la cuota (0 si no paga).');
      return;
    }
    const free = amount === 0;
    const account = dialog.querySelector('#due-account').value;
    const incomeField = dialog.querySelector('[data-income-field]');
    save.disabled = true;
    try {
      await apiFetch(`/users/${encodeURIComponent(login)}/dues`, {
        method: 'POST',
        body: JSON.stringify({
          year,
          amount,
          account_id: free ? null : Number(account),
          income_account_id:
            free || incomeField.hidden ? null : Number(dialog.querySelector('#due-income').value),
          occurred_on: free ? null : dialog.querySelector('#due-date').value || null,
          start_date: dialog.querySelector('#due-date').value || null,
        }),
      });
      rememberAccount(LAST_ACCOUNT_KEY, account);
      showFeedback(`Cuota de ${year} apuntada.`);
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
