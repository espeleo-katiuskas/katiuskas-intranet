// Shared by accounting.js (the chart-of-accounts tree itself) and
// account.js (a single account's own "otra cuenta" picker) — grouping
// GET /accounts's own flat, pre-order list back into parent_id ->
// children preserves each group's own display order exactly, since a
// pre-order walk always visits one parent's whole subtree before its
// next sibling: filtering that flat list down to a single parent_id,
// in the order it already comes in, *is* that parent's sibling order.
// No separate tree-building pass needed.
function childrenByParent(accounts) {
  const map = new Map();
  for (const account of accounts) {
    const key = account.parent_id ?? 'root';
    if (!map.has(key)) map.set(key, []);
    map.get(key).push(account);
  }
  return map;
}

// Flattens the tree into that same depth-first, pre-order order, each
// entry now also carrying its own depth (for indentation) and whether
// it's first/last among its own siblings (for accounting.js's own
// move-up/down buttons).
function flattenAccountTree(accounts) {
  const map = childrenByParent(accounts);
  const result = [];
  function walk(parentKey, depth) {
    const siblings = map.get(parentKey) ?? [];
    siblings.forEach((account, index) => {
      result.push({ account, depth, isFirst: index === 0, isLast: index === siblings.length - 1 });
      walk(account.id, depth + 1);
    });
  }
  walk('root', 0);
  return result;
}

// The accounts to show when some are left out (hidden ones): those for
// which isShown(account) holds, each re-parented onto its nearest shown
// ancestor so a shown account under a hidden one still hangs from
// something in the tree — dropping the hidden row alone would leave its
// children out of the walk altogether, since flattenAccountTree only
// reaches what descends from a root. Order is kept (still pre-order).
function shownAccounts(accounts, isShown) {
  const byId = new Map(accounts.map((account) => [account.id, account]));
  return accounts.filter(isShown).map((account) => {
    let parentId = account.parent_id ?? null;
    while (parentId != null && !isShown(byId.get(parentId)))
      parentId = byId.get(parentId).parent_id ?? null;
    return { ...account, parent_id: parentId ?? undefined };
  });
}

// An account's own name, plus its code in parentheses when it has one
// (see Account's own doc comment — not every account does) — shared
// label text for anywhere an account shows up in a dropdown or a
// heading, so it isn't reformatted slightly differently in each place.
function accountLabel(account) {
  const codeSuffix = account.code ? ` (${account.code})` : '';
  return `${account.name}${codeSuffix}`;
}

// What an account is mainly for (the API's `type`; none is allowed): its name and a
// line saying what it means, for the pickers of the create/edit dialogs and for the
// account's own page.
const accountTypes = {
  asset: { label: 'Activo', hint: 'su saldo es dinero que tiene de verdad el club' },
  income: { label: 'Ingresos', hint: 'se usa sobre todo para lo que entra' },
  expense: { label: 'Gastos', hint: 'se usa sobre todo para lo que sale' },
};

// The options of a type picker, with the account's current type selected.
function accountTypeOptions(selected = null) {
  const options = Object.entries(accountTypes).map(
    ([value, { label, hint }]) =>
      `<option value="${value}"${selected === value ? ' selected' : ''}>${label} — ${hint}</option>`,
  );
  return `<option value=""${selected ? '' : ' selected'}>Sin tipo</option>${options.join('')}`;
}

// What the API's accounting error codes say, in the club's own words; anything else
// falls back to the API's message.
const accountingErrors = {
  not_income_for_dues_licenses:
    'Una cuenta para cuotas anuales o para licencias tiene que ser de tipo «ingresos» (propio o heredado de su cuenta superior), y no se puede cambiar el tipo de una cuenta, ni moverla, si eso deja de cumplirse.',
  account_has_children:
    'Una cuenta que agrupa otras cuentas no puede tener transacciones: usa una de sus cuentas hijas.',
  parent_has_entries:
    'Una cuenta que ya tiene transacciones no puede tener cuentas hijas: elige otra cuenta superior.',
  not_income_for_distributions:
    'La cuenta por defecto de los repartos, y la de un reparto, tienen que ser de tipo «ingresos»: no se puede marcar así una de otro tipo, ni cambiar el tipo de una que se usa para ello.',
};

function accountingErrorText(err) {
  return accountingErrors[err.code] ?? err.message;
}

// The address of one transaction on the page of one of its accounts: the page lists the ledger up
// to the transaction and leaves its detail open, as if somebody had scrolled to it and clicked it.
// The fragment is read by `account.js` (`revealTransaction`); `accountId` may also be a group's.
function transactionLink(accountId, transactionId) {
  return `/cuenta?id=${accountId}#transaccion-${transactionId}`;
}

// The address that takes to a transaction when only its id is known (the payment of a due, a
// license, a distribution or a sale of material): `/cuenta` finds an account that has it and goes
// to `transactionLink`. Only admin, board and money can open the accounting, so the pages that
// anyone else sees must not show it.
function transactionPageLink(transactionId) {
  return `/cuenta?transaction=${transactionId}`;
}

// An <a> to a transaction around already-escaped `html`, or just the html if there is none.
function transactionAnchor(transactionId, html) {
  if (transactionId == null) return html;
  return `<a href="${transactionPageLink(transactionId)}" title="Ver la transacción en Contabilidad">${html}</a>`;
}

export {
  transactionPageLink,
  transactionAnchor,
  transactionLink,
  accountingErrorText,
  childrenByParent,
  flattenAccountTree,
  shownAccounts,
  accountLabel,
  accountTypes,
  accountTypeOptions,
};
