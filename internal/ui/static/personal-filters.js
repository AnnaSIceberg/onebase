// Personal list conditions are posted separately from column preferences.
(function () {
  const multiple = op => ['in','not_in','groups','not_groups'].includes(op);
  const groups = op => op.includes('group');
  function add(row, id, label) {
    const values = row.querySelector('[data-values]');
    if (!multiple(row.querySelector('[data-kind]').value)) values.replaceChildren();
    if (Array.from(values.querySelectorAll('input')).some(input => input.value === id)) return;
    const chip = document.createElement('button');
    chip.type = 'button';
    chip.className = 'btn btn-sm';
    chip.dataset.remove = '';
    chip.title = 'Убрать';
    chip.textContent = label + ' ×';
    const input = document.createElement('input');
    input.type = 'hidden';
    input.name = 'v.' + row.dataset.comparison;
    input.value = id;
    chip.append(input);
    values.append(chip);
    row.querySelector('input[type=checkbox]').checked = true;
  }
  function choose(row) {
    const op = row.querySelector('[data-kind]').value;
    const dialog = document.createElement('dialog');
    dialog.style.cssText = 'width:min(520px,90vw);border:1px solid #cbd5e1;border-radius:10px;padding:16px';
    dialog.innerHTML = '<strong></strong><form><input type="search" placeholder="Поиск"><button class="btn">Найти</button></form><div style="max-height:50vh;overflow:auto"></div><button type="button" class="btn">Ещё</button> <button type="button" class="btn">Готово</button>';
    dialog.querySelector('strong').textContent = groups(op) ? 'Выбор групп' : 'Выбор значений';
    const [search,more,done] = dialog.querySelectorAll('button');
    const list = dialog.querySelector('div');
    let offset = 0, query = '';
    async function load() {
      search.disabled = more.disabled = true;
      try {
        const params = new URLSearchParams({field:row.dataset.comparison,group:groups(op)?'1':'0',q:query,offset});
        const res = await fetch(row.closest('form').getAttribute('action') + '?' + params);
        if (!res.ok) throw Error();
        const items = await res.json();
        if (!offset) list.replaceChildren();
        if (!items.length && !offset) list.textContent = 'Ничего не найдено';
        more.hidden = items.length <= 50;
        for (const [id,label] of items.slice(0,50)) {
          const btn = document.createElement('button');
          btn.type = 'button';
          btn.className = 'btn btn-sm';
          btn.style.cssText = 'display:block;width:100%;text-align:left;white-space:normal';
          btn.textContent = label;
          btn.disabled = multiple(op) && Array.from(row.querySelectorAll('[data-values] input')).some(x => x.value === id);
          btn.onclick = () => {
            add(row,id,label);
            if (multiple(op)) btn.disabled = true;
            else dialog.close();
          };
          list.append(btn);
        }
        offset += 50;
      } catch (_) { list.textContent = 'Не удалось получить варианты'; more.hidden = true; }
      finally { search.disabled = more.disabled = false; }
    }
    dialog.querySelector('form').onsubmit = e => {
      e.preventDefault();
      if (search.disabled) return;
      offset = 0; query = dialog.querySelector('input').value; load();
    };
    more.onclick = load;
    done.onclick = () => dialog.close();
    dialog.onclose = () => dialog.remove();
    document.body.append(dialog);
    dialog.showModal();
    load();
  }
  document.addEventListener('click', e => {
    const row = e.target.closest('[data-comparison]');
    if (!row) return;
    if (e.target.closest('[data-choose]')) choose(row);
    const chip = e.target.closest('[data-remove]');
    if (chip) {
      chip.remove();
      if (!row.querySelector('[data-remove]')) row.querySelector('input[type=checkbox]').checked = false;
    }
  });
  document.addEventListener('change', e => {
    const row = e.target.closest('[data-comparison]');
    if (!row) return;
    if (e.target.hasAttribute('data-day-only')) {
      for (const input of row.querySelectorAll('[name^="v."]')) {
        const value = input.value;
        input.type = e.target.checked ? 'date' : 'datetime-local';
        if (value) input.value = e.target.checked ? value.slice(0,10) : value + 'T00:00';
      }
      if (row.querySelector('[name^="v."]').value) row.querySelector('input[type=checkbox]').checked = true;
      return;
    }
    if (e.target.type === 'checkbox') return;
    const op = row.querySelector('[data-kind]');
    const end = row.querySelector('[data-end]');
    if (end) end.hidden = end.disabled = !['oo','cc','co','oc'].includes(op.value);
    const values = row.querySelector('[data-values]');
    if (values && op === e.target) {
      const previous = op.dataset.previous || Array.from(op.options).find(x => x.defaultSelected)?.value || 'eq';
      if (groups(previous) !== groups(op.value)) values.replaceChildren();
      if (!multiple(op.value)) Array.from(values.children).slice(1).forEach(x=>x.remove());
      op.dataset.previous = op.value;
    }
    row.querySelector('input[type=checkbox]').checked = true;
  });
  document.addEventListener('submit', e => {
    if (!e.target.matches('[data-personal-filter]') || e.submitter?.value === 'reset') return;
    for (const row of e.target.querySelectorAll('[data-comparison]')) {
      if (!row.querySelector('input[type=checkbox]').checked) continue;
      const inputs = row.querySelectorAll('[name^="v."]:enabled');
      if (!inputs.length || Array.from(inputs).some(x => !x.value)) {
        e.preventDefault();
        e.target.querySelector('[role=alert]').textContent = 'Заполните значение — ' + row.querySelector('label').textContent.trim();
        return;
      }
    }
  },true);
})();