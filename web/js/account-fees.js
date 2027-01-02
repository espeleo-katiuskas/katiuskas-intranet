// "Cuotas y licencias" of a transaction, new or being edited, on the page of an asset account: the
// people one payment is for (a family, usually), with each one's annual due and license. The amounts are looked up, and
// the whole is recorded at once with `POST /dues-and-licenses`.
import { apiFetch, escapeHtml, formatCurrency, showError } from './api.js';
import { extensionCandidates, onLeaveAllYear, priceOf } from './license-add-dialog.js';
import { loadPaymentAccounts } from './payment-accounts.js';

const euros = (cents) => formatCurrency(cents / 100);
const toCents = (amount) => Math.round(Number(amount) * 100);

// `prefix` is the dialog's ("nt" or "et"); `onChange` is called whenever the amounts or the people
// change.
export function setupAccountFees({ prefix, onChange }) {
  const byId = (name) => document.getElementById(`${prefix}-${name}`);
  const box = byId('fees');
  const list = byId('fees-people');
  const search = byId('fees-search');
  const yearInput = byId('fees-year');
  const dateInput = byId('date');

  let entries = []; // the picker's: { id: login, label }
  let users = new Map(); // login -> User, for the birth date
  let types = [];
  let accounts = { dues: [], licenses: [] };
  // What is chosen: { login, name, data, dueOn, amount, license }. `data` is null while it loads.
  let people = [];
  let yearEdited = false;
  let loaded = null;

  function loadCatalogs() {
    loaded ??= Promise.all([
      apiFetch('/users'),
      apiFetch('/license-types'),
      loadPaymentAccounts(),
    ]).then(([allUsers, allTypes, found]) => {
      users = new Map(allUsers.map((u) => [u.login, u]));
      types = allTypes;
      accounts = found;
      for (const [id, options] of [
        ['fees-dues-account', found.dues],
        ['fees-license-account', found.licenses],
      ]) {
        byId(id).innerHTML = options
          .map((a) => `<option value="${a.id}">${escapeHtml(a.name)}</option>`)
          .join('');
      }
    });
    return loaded;
  }

  const year = () => Number(yearInput.value);
  const typesById = () => Object.fromEntries(types.map((t) => [t.id, t]));

  // The licenses a person can pay now: those already entered and not paid, and the ones the club
  // processes that they can have. A new one needs the due, paid already or in this same payment.
  function licenseOptions(person) {
    const { data } = person;
    const kinds = typesById();
    const pending = data.licenses
      .filter((l) => l.year === year() && !l.paid && l.price > 0)
      .map((l) => ({
        value: `paid:${l.id}`,
        label: `${l.type}, ya apuntada y sin pagar`,
        cents: toCents(l.price),
        licenseId: l.id,
      }));
    const due = data.duePaid || person.dueOn;
    if (!due || onLeaveAllYear(data.leaves, year())) return pending;
    const managed = data.licenses.filter(
      (l) => l.year === year() && kinds[l.license_type_id]?.can_process,
    );
    const born = Number(users.get(person.login)?.birth_date?.slice(0, 4));
    const age = born > 1900 ? year() - born : null;
    const offered = [];
    for (const type of types) {
      if (!type.can_process) continue;
      if (age != null && type.min_age != null && age < type.min_age) continue;
      if (age != null && type.max_age != null && age > type.max_age) continue;
      const price = priceOf(type, year());
      if (!(price > 0)) continue;
      // With a license of the club that year already, only an extension of it.
      const base = managed.length
        ? extensionCandidates(data.licenses, kinds, type, year())[0]
        : null;
      if (managed.length && !base) continue;
      const basePrice = base ? priceOf(kinds[base.license_type_id], year()) : 0;
      offered.push({
        value: `new:${type.id}`,
        label: base ? `${type.name} (ampliación de ${base.type})` : type.name,
        cents: toCents(price) - toCents(basePrice ?? 0),
        typeId: type.id,
        extendsId: base?.id ?? null,
      });
    }
    return [...pending, ...offered];
  }

  const chosenLicense = (person) =>
    person.data ? (licenseOptions(person).find((o) => o.value === person.license) ?? null) : null;
  const dueCents = (person) => (person.dueOn && person.amount !== '' ? toCents(person.amount) : 0);
  const totals = () => ({
    dues: people.reduce((sum, p) => sum + dueCents(p), 0),
    licenses: people.reduce((sum, p) => sum + (chosenLicense(p)?.cents ?? 0), 0),
  });

  function card(person, index) {
    const head = `<div class="fee-person-head"><strong>${escapeHtml(person.name)}</strong>
      <button type="button" class="btn btn-secondary btn-small" data-remove-person="${index}">Quitar</button></div>`;
    if (!person.data) return `<div class="fee-person">${head}<p class="hint">Cargando…</p></div>`;
    const { data } = person;
    const due = data.duePaid
      ? `<p class="hint">Cuota de ${year()} ya apuntada.</p>`
      : `<div class="fee-person-row">
          <label class="checkbox-label"><input type="checkbox" data-due-on="${index}"${person.dueOn ? ' checked' : ''}> <span>Cuota</span></label>
          <input type="number" min="0" step="0.01" class="fee-amount" data-due-amount="${index}" value="${escapeHtml(String(person.amount))}" aria-label="Importe de la cuota de ${escapeHtml(person.name)} (€)"${person.dueOn ? '' : ' disabled'}>
          <span>€</span>
        </div>`;
    const options = licenseOptions(person);
    const select = options.length
      ? `<select data-license="${index}" aria-label="Licencia de ${escapeHtml(person.name)}">
          <option value="">Sin licencia</option>
          ${options
            .map(
              (o) =>
                `<option value="${o.value}"${o.value === person.license ? ' selected' : ''}>${escapeHtml(`${o.label} (${euros(o.cents)})`)}</option>`,
            )
            .join('')}
        </select>`
      : '<p class="hint">No hay ninguna licencia que pueda pagar.</p>';
    const leave = onLeaveAllYear(data.leaves, year())
      ? `<p class="hint">Está de baja temporal todo ${year()}.</p>`
      : '';
    return `<div class="fee-person">${head}${leave}${due}${select}</div>`;
  }

  function summary() {
    const { dues, licenses } = totals();
    const lines = [];
    const line = (what, cents, selectId) => {
      const select = byId(selectId);
      const name = select.selectedOptions[0]?.textContent;
      lines.push(
        `<li>${what}: <strong>${euros(cents)}</strong>${name ? ` en «${escapeHtml(name)}»` : ''}</li>`,
      );
    };
    if (dues) line('Cuotas', dues, 'fees-dues-account');
    if (licenses) line('Licencias', licenses, 'fees-license-account');
    byId('fees-summary').innerHTML = lines.join('');
    byId('fees-dues-account-field').hidden = !dues || accounts.dues.length < 2;
    byId('fees-license-account-field').hidden = !licenses || accounts.licenses.length < 2;
    const missing = [];
    if (dues && !accounts.dues.length) missing.push('cuotas');
    if (licenses && !accounts.licenses.length) missing.push('licencias');
    const warning = byId('fees-warning');
    warning.hidden = !missing.length;
    warning.textContent = `No hay ninguna cuenta de ingresos marcada para ${missing.join(' ni para ')}: se marca al editar la cuenta, en Contabilidad.`;
  }

  function changed() {
    summary();
    onChange();
  }

  function render() {
    list.innerHTML = people.map(card).join('');
    changed();
  }

  // Reads what is known of a person for the year and proposes what they would pay: the due if it is
  // not recorded yet, and a license they have already asked for.
  async function loadPerson(person) {
    const forYear = year();
    person.data = null;
    const base = `/users/${encodeURIComponent(person.login)}`;
    try {
      await loadCatalogs();
      const [fee, dues, licenses, leaves] = await Promise.all([
        apiFetch(`${base}/due-fee?year=${forYear}`),
        apiFetch(`${base}/dues`),
        apiFetch(`${base}/licenses`),
        apiFetch(`${base}/leaves`),
      ]);
      // Removed, or the year changed, meanwhile.
      if (!people.includes(person) || year() !== forYear) return;
      const duePaid = dues.some((d) => d.year === forYear);
      person.data = { duePaid, licenses, leaves };
      person.amount = fee.amount ?? '';
      person.dueOn = !duePaid && !onLeaveAllYear(leaves, forYear);
      person.license = licenses.find((l) => l.year === forYear && !l.paid && l.price > 0)?.id ?? '';
      if (person.license) person.license = `paid:${person.license}`;
    } catch (err) {
      people = people.filter((p) => p !== person);
      showError(err.message);
    }
    render();
  }

  // Adds the person typed in the box, if it names one who is not in the list yet.
  function add() {
    const typed = search.value.trim();
    const entry = entries.find((e) => e.label === typed);
    if (!entry) return false;
    search.value = '';
    if (people.some((p) => p.login === entry.id) || !year()) return true;
    const person = { login: entry.id, name: entry.label.replace(/ #.*$/, ''), data: null };
    people.push(person);
    render();
    loadPerson(person);
    return true;
  }

  // On "change", not on every key: a name may be the beginning of another.
  search.addEventListener('change', add);
  // Enter in the box adds the person; it does not send the whole form.
  search.addEventListener('keydown', (event) => {
    if (event.key !== 'Enter') return;
    // With a name highlighted in the list, the picker chooses it after this.
    event.preventDefault();
    add();
  });
  list.addEventListener('click', (event) => {
    const button = event.target.closest('button[data-remove-person]');
    if (!button) return;
    people.splice(Number(button.dataset.removePerson), 1);
    render();
  });
  list.addEventListener('change', (event) => {
    const { dueOn, license } = event.target.dataset;
    if (dueOn !== undefined) {
      people[Number(dueOn)].dueOn = event.target.checked;
      render();
    } else if (license !== undefined) {
      people[Number(license)].license = event.target.value;
      changed();
    }
  });
  list.addEventListener('input', (event) => {
    const { dueAmount } = event.target.dataset;
    if (dueAmount === undefined) return;
    people[Number(dueAmount)].amount = event.target.value;
    changed();
  });
  for (const id of ['fees-dues-account', 'fees-license-account']) {
    byId(id).addEventListener('change', summary);
  }

  // The year follows the date (the next one in December) until it is typed.
  function fillYear() {
    const date = dateInput.value;
    if (yearEdited || !date) return;
    const value = String(Number(date.slice(0, 4)) + (date.slice(5, 7) === '12' ? 1 : 0));
    if (value === yearInput.value) return;
    yearInput.value = value;
    reload();
  }

  function reload() {
    for (const person of people) {
      person.data = null;
      if (year()) loadPerson(person);
    }
    render();
  }

  dateInput.addEventListener('change', fillYear);
  yearInput.addEventListener('change', () => {
    yearEdited = true;
    reload();
  });

  return {
    setEntries(picker) {
      entries = picker;
    },
    // People are added only on an asset account; what the transaction has already recorded
    // (`recorded`, a text for each) is listed anywhere.
    show(canAdd, recorded = []) {
      box.hidden = !canAdd && recorded.length === 0;
      byId('fees-add').hidden = !canAdd;
      byId('fees-recorded').hidden = recorded.length === 0;
      byId('fees-recorded-list').innerHTML = recorded
        .map((text) => `<li>${escapeHtml(text)}</li>`)
        .join('');
      if (canAdd) loadCatalogs().catch((err) => showError(err.message));
    },
    reset() {
      people = [];
      yearEdited = false;
      yearInput.value = '';
      search.value = '';
      render();
      fillYear();
    },
    count: () => people.length,
    has: (login) => people.some((p) => p.login === login),
    names: () => people.map((p) => p.name),
    year,
    totalCents: () => totals().dues + totals().licenses,
    // What goes to the API about the people; throws, with a message, if something is missing.
    body() {
      const chosen = people.map((person) => {
        if (!person.data) throw new Error('Espera a que carguen los datos de cada socio.');
        const license = chosenLicense(person);
        if (person.dueOn && (person.amount === '' || !(Number(person.amount) >= 0))) {
          throw new Error(`Indica el importe de la cuota de ${person.name} (0 si no paga).`);
        }
        if (!person.dueOn && !license) {
          throw new Error(`No hay nada marcado para ${person.name}: márcalo o quítalo.`);
        }
        return {
          login: person.login,
          year: year(),
          due: person.dueOn ? Number(person.amount) : null,
          license_type_id: license?.typeId ?? null,
          extends_license_id: license?.extendsId ?? null,
          license_id: license?.licenseId ?? null,
        };
      });
      const account = (id, options) => (options.length > 1 ? Number(byId(id).value) : null);
      return {
        people: chosen,
        dues_income_account_id: account('fees-dues-account', accounts.dues),
        license_income_account_id: account('fees-license-account', accounts.licenses),
      };
    },
  };
}
