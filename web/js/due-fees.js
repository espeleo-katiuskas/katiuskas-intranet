// "Cuota anual por edad" on /cuotas (admin): the bands of ages with what the annual due costs in
// each (`GET/POST/PUT/DELETE /due-fees`). The age is the one the person turns in the year the due
// covers. A band that costs 0 € is recorded with no payment.
import { apiFetch, formatCurrency, showError, showFeedback } from './api.js';
import { initModal, openModal } from './modal.js';
import { isAdminPage as isAdmin } from './licenses.js';

if (isAdmin) {
  const body = document.getElementById('bands-body');
  const dialog = document.getElementById('band-dialog');
  initModal(dialog);
  let bands = [];
  let editing = null; // the band being edited, null for a new one

  const ageText = (b) => (b.max_age == null ? `${b.min_age} o más` : `${b.min_age} a ${b.max_age}`);

  function render() {
    body.innerHTML = bands.length
      ? bands
          .map(
            (b) => `<tr>
              <td class="nowrap">${ageText(b)}</td>
              <td class="balance-cell">${formatCurrency(b.amount)}</td>
              <td class="nowrap">
                <button type="button" class="btn btn-secondary btn-small" data-edit="${b.id}">Editar</button>
                <button type="button" class="btn btn-danger btn-small" data-delete="${b.id}">Borrar</button>
              </td>
            </tr>`,
          )
          .join('')
      : '<tr><td colspan="3">No hay franjas: no se propone ninguna cuota.</td></tr>';
  }

  async function load() {
    try {
      bands = await apiFetch('/due-fees');
      render();
    } catch (err) {
      showError(err.message);
    }
  }

  function open(band) {
    editing = band;
    document.getElementById('band-dialog-title').textContent = band
      ? 'Editar franja de edad'
      : 'Nueva franja de edad';
    document.getElementById('band-min-age').value = band?.min_age ?? '';
    document.getElementById('band-max-age').value = band?.max_age ?? '';
    document.getElementById('band-amount').value = band?.amount ?? '';
    openModal(dialog);
  }

  document.getElementById('new-fee-button').addEventListener('click', () => open(null));

  body.addEventListener('click', async (event) => {
    const edit = event.target.closest('button[data-edit]');
    if (edit) {
      open(bands.find((b) => b.id === Number(edit.dataset.edit)));
      return;
    }
    const del = event.target.closest('button[data-delete]');
    if (!del) return;
    const band = bands.find((b) => b.id === Number(del.dataset.delete));
    if (
      !confirm(`¿Borrar la franja de ${ageText(band)} años? Las cuotas ya apuntadas no cambian.`)
    ) {
      return;
    }
    try {
      await apiFetch(`/due-fees/${band.id}`, { method: 'DELETE' });
      showFeedback('Franja borrada.');
      await load();
    } catch (err) {
      showError(err.message);
    }
  });

  document.getElementById('save-band').addEventListener('click', async (event) => {
    const min = document.getElementById('band-min-age').value;
    const max = document.getElementById('band-max-age').value;
    const amount = document.getElementById('band-amount').value;
    if (min === '' || amount === '') {
      showError('Indica la edad mínima y la cuota.');
      return;
    }
    const button = event.currentTarget;
    button.disabled = true;
    try {
      await apiFetch(editing ? `/due-fees/${editing.id}` : '/due-fees', {
        method: editing ? 'PUT' : 'POST',
        body: JSON.stringify({
          min_age: Number(min),
          max_age: max === '' ? null : Number(max),
          amount: Number(amount),
        }),
      });
      showFeedback('Franja guardada.');
      dialog.close();
      await load();
    } catch (err) {
      showError(err.message);
    } finally {
      button.disabled = false;
    }
  });

  await load();
}
