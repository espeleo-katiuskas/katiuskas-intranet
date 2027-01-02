// "Cuota": records the annual due of a person, together with its payment in the accounting (the
// amount into the asset account the money went into, out of the income account that accepts dues:
// `POST /users/{login}/dues` with `account_id` and `amount`). The amount is proposed from the age
// the person turns that year (`GET /users/{login}/due-fee`) and can be changed; an amount of 0, as
// for a child, is recorded with no payment at all. For a person with no membership yet it also
// starts one, on the day of the payment. A license of the club for the same year can be chosen too,
// and then both are paid in one transaction (`POST /users/{login}/dues-with-license`). The dialog
// is built the first time it is opened.
import { ageVerb } from './age-verb.js';
import { apiFetch, escapeHtml, formatCurrency, showError, showFeedback } from './api.js';
import { priceOf } from './license-add-dialog.js';
import { initModal, openModal } from './modal.js';
import {
  accountOptions,
  loadPaymentAccounts,
  rememberAccount,
  rememberedAccount,
} from './payment-accounts.js';

const LAST_ACCOUNT_KEY = 'katiuskas:due-account';

let dialog = null;
// The licenses the open dialog offers: { id, name, price }.
let offered = [];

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
      <div class="field" data-license-field>
        <label for="due-license">Licencia federativa</label>
        <select id="due-license"></select>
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
        <label for="due-income">Cuenta de ingresos de la cuota</label>
        <select id="due-income"></select>
      </div>
      <div class="field" data-license-income-field hidden>
        <label for="due-license-income">Cuenta de ingresos de la licencia</label>
        <select id="due-license-income"></select>
      </div>
    </div>
    <p data-total hidden></p>
    <p class="hint" data-hint>Se anota en Contabilidad una transacción con el importe de la cuota.
      Si el cobro ya está anotado allí, regístrala desde esa transacción.</p>
    <div class="panel-actions">
      <button type="button" class="btn btn-primary btn-small" data-save>Apuntar cuota</button>
      <button type="button" class="btn btn-secondary btn-small" data-modal-close>Cancelar</button>
    </div>`;
  document.body.append(el);
  initModal(el);
  el.querySelector('#due-amount').addEventListener('input', sync);
  el.querySelector('#due-license').addEventListener('change', sync);
  return el;
}

function chosenLicense() {
  const id = Number(dialog.querySelector('#due-license').value);
  return offered.find((l) => l.id === id) ?? null;
}

// What the dialog shows depends on what is to be collected: a due of 0 with no license has no date,
// account or income account to ask for. `accounts` are those of loadPaymentAccounts.
let accounts = null;

function sync() {
  const q = (selector) => dialog.querySelector(selector);
  const raw = q('#due-amount').value;
  const amount = Number(raw);
  const license = chosenLicense();
  const freeDue = raw !== '' && amount === 0;
  const free = freeDue && !license;
  for (const field of dialog.querySelectorAll('[data-pay]')) field.hidden = free;
  q('[data-income-field]').hidden = freeDue || accounts.dues.length < 2;
  q('[data-license-income-field]').hidden = !license || accounts.licenses.length < 2;
  const total = q('[data-total]');
  total.hidden = !license;
  if (license) {
    const sum = (Math.round(amount * 100) + Math.round(license.price * 100)) / 100;
    total.innerHTML = `<strong>Total a cobrar: ${escapeHtml(formatCurrency(sum))}</strong> (cuota ${escapeHtml(formatCurrency(amount))} + licencia ${escapeHtml(formatCurrency(license.price))}).`;
  }
  const save = q('[data-save]');
  if (license) save.textContent = 'Apuntar cuota y licencia';
  else save.textContent = free ? 'Apuntar sin cobro' : 'Apuntar cuota';

  let problem = '';
  if (!free && accounts.assets.length === 0) {
    problem = 'No hay ninguna cuenta de tipo activo en la que ingresar el cobro.';
  } else if (!freeDue && accounts.dues.length === 0) {
    problem =
      'No hay ninguna cuenta de ingresos marcada para cuotas: se marca al editar la cuenta, en Contabilidad.';
  } else if (license && accounts.licenses.length === 0) {
    problem =
      'No hay ninguna cuenta de ingresos marcada para licencias: se marca al editar la cuenta, en Contabilidad.';
  }
  save.disabled = problem !== '';
  const hint = q('[data-hint]');
  hint.hidden = free && !problem;
  if (problem) hint.textContent = problem;
  else if (license) {
    hint.textContent =
      'Se anota en Contabilidad una sola transacción con la cuota y la licencia. La tramitación y la entrega se anotan después.';
  } else {
    hint.textContent =
      'Se anota en Contabilidad una transacción con el importe de la cuota. Si el cobro ya está anotado allí, regístrala desde esa transacción.';
  }
}

// The licenses of the club that can be paid with the due: those with a price for the year that are
// for the person's age (the year minus the year of birth).
function licensesFor(types, year, birthYear) {
  return types
    .filter((t) => {
      if (!t.can_process) return false;
      if (birthYear == null) return true;
      const age = year - birthYear;
      return (t.min_age == null || age >= t.min_age) && (t.max_age == null || age <= t.max_age);
    })
    .map((t) => ({ id: t.id, name: t.name, price: priceOf(t, year) }))
    .filter((t) => t.price > 0);
}

export async function openDueDialog({ login, who, year, onSaved }) {
  dialog ??= build();
  dialog.querySelector('[data-who]').textContent = `${who} — cuota de ${year}.`;
  const save = dialog.querySelector('[data-save]');
  let found;
  let fee;
  let person;
  let types;
  try {
    [found, fee, person, types] = await Promise.all([
      loadPaymentAccounts(),
      apiFetch(`/users/${encodeURIComponent(login)}/due-fee?year=${year}`),
      // The birthday tells whether the age is reached already; the line reads without it too.
      apiFetch(`/users/${encodeURIComponent(login)}`).catch(() => null),
      // Without them the due is recorded on its own.
      apiFetch('/license-types').catch(() => []),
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
  accounts = found;
  const born = Number(person?.birth_date?.slice(0, 4));
  offered = licensesFor(types, year, born > 1900 ? born : null);
  dialog.querySelector('#due-license').innerHTML =
    '<option value="">Ninguna: solo la cuota</option>' +
    offered
      .map(
        (l) =>
          `<option value="${l.id}">${escapeHtml(`${l.name} (${formatCurrency(l.price)})`)}</option>`,
      )
      .join('');
  dialog.querySelector('[data-license-field]').hidden = offered.length === 0;
  dialog.querySelector('#due-license-income').innerHTML = accountOptions(found.licenses);
  sync();

  save.onclick = async () => {
    const amount = Number(dialog.querySelector('#due-amount').value);
    if (dialog.querySelector('#due-amount').value === '' || !(amount >= 0)) {
      showError('Indica el importe de la cuota (0 si no paga).');
      return;
    }
    const license = chosenLicense();
    const free = amount === 0 && !license;
    const account = dialog.querySelector('#due-account').value;
    const incomeField = dialog.querySelector('[data-income-field]');
    save.disabled = true;
    try {
      const date = dialog.querySelector('#due-date').value || null;
      const licenseIncome = dialog.querySelector('[data-license-income-field]');
      await apiFetch(
        `/users/${encodeURIComponent(login)}/${license ? 'dues-with-license' : 'dues'}`,
        {
          method: 'POST',
          body: JSON.stringify({
            year,
            amount,
            account_id: free ? null : Number(account),
            income_account_id:
              amount === 0 || incomeField.hidden
                ? null
                : Number(dialog.querySelector('#due-income').value),
            occurred_on: free ? null : date,
            start_date: date,
            ...(license && {
              license_type_id: license.id,
              license_income_account_id: licenseIncome.hidden
                ? null
                : Number(dialog.querySelector('#due-license-income').value),
            }),
          }),
        },
      );
      rememberAccount(LAST_ACCOUNT_KEY, account);
      showFeedback(
        license ? `Cuota y licencia de ${year} apuntadas.` : `Cuota de ${year} apuntada.`,
      );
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
