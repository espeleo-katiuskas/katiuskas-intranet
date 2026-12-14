// /cuotas: the annual dues and the federative licenses of one year, side by side. The year is the
// page's, so it is chosen here; each part reads and draws its own.
import { licenseYears, loadLicenses } from './licenses.js';
import { dueYears, loadDues } from './dues.js';

const yearSelect = document.getElementById('year-select');

// The years offered are the ones that have dues or licenses, plus this one and the next (a license
// asked for in December covers the following year).
async function loadYears() {
  const now = new Date().getFullYear();
  const [withLicenses, withDues] = await Promise.all([licenseYears(), dueYears()]);
  const years = [...new Set([now + 1, now, ...withLicenses, ...withDues])].sort((a, b) => b - a);
  yearSelect.innerHTML = years.map((y) => `<option value="${y}">${y}</option>`).join('');
  yearSelect.value = String(now);
}

function reload() {
  return Promise.all([loadDues(Number(yearSelect.value)), loadLicenses()]);
}

yearSelect.addEventListener('change', reload);
await loadYears();
await reload();
