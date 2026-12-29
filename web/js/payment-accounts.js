// The accounts a payment of a due or a license is recorded in, as the dialogs of both offer them:
// the asset accounts the money can go into (caja, banco…) and the income accounts that accept dues
// or licenses (marked in Contabilidad). Only accounts with no children, not hidden. Read once.
import { apiFetch, escapeHtml } from './api.js';

let accounts = null;

export async function loadPaymentAccounts() {
  if (accounts) return accounts;
  const all = await apiFetch('/accounts');
  const groups = new Set(all.map((a) => a.parent_id));
  const leaves = all.filter((a) => !a.hidden && !groups.has(a.id));
  accounts = {
    assets: leaves.filter((a) => a.effective_type === 'asset'),
    licenses: leaves.filter((a) => a.allows_licenses && a.effective_type === 'income'),
    dues: leaves.filter((a) => a.allows_dues && a.effective_type === 'income'),
    federation: leaves.find((a) => a.federation_fees),
  };
  return accounts;
}

export function accountOptions(list, selected) {
  return list
    .map(
      (a) =>
        `<option value="${a.id}"${String(a.id) === selected ? ' selected' : ''}>${escapeHtml(a.name)}</option>`,
    )
    .join('');
}

// The asset account used last, remembered between uses of a dialog.
export function rememberedAccount(key) {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

export function rememberAccount(key, value) {
  try {
    localStorage.setItem(key, value);
  } catch {
    // no storage: nothing is remembered
  }
}
