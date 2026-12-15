(function () {
  'use strict';
  function update(root) {
    root.querySelectorAll('[data-ob-report-write-enabled-by]').forEach(function (button) {
      var control = button.form && button.form.elements.namedItem(button.dataset.obReportWriteEnabledBy);
      button.disabled = !control || control.type !== 'checkbox' || !control.checked;
    });
    root.querySelectorAll('[data-report-param-visible]').forEach(function (container) {
      var form = container.closest('form');
      var when;
      try { when = JSON.parse(container.getAttribute('data-report-param-visible')); }
      catch (_) { container.hidden = true; return; }
      var control = form && when && form.elements.namedItem(when.param);
      if (!control || control.type !== 'checkbox' || typeof when.equals !== 'boolean') {
        container.hidden = true;
        return;
      }
      // Hiding is presentation only: never disable, clear or rewrite either
      // period. All independent values remain in the submitted form.
      container.hidden = control.checked !== when.equals;
    });
  }
  function uncheckExclusiveFlag(control) {
    var form = control && control.form;
    if (!form || control.type !== 'checkbox' || !control.checked || !form.dataset.obReportExclusive) return;
    var pairs = JSON.parse(form.dataset.obReportExclusive);
    pairs.forEach(function (pair) {
      var index = pair.indexOf(control.name);
      if (index < 0) return;
      var other = form.elements.namedItem(pair[1 - index]);
      if (other && other.type === 'checkbox') other.checked = false;
    });
  }

  function changeReferenceType(control) {
    var group = control.closest('[data-report-reference-group]');
    group.querySelectorAll('[data-report-reference-option]').forEach(function (option) {
      var active = option.getAttribute('data-report-reference-option') === control.value;
      option.disabled = !active;
      option.hidden = !active;
      var reference = option.querySelector('select');
      if (!active && reference.value) {
        reference.value = '';
        reference.dispatchEvent(new Event('change', {bubbles: true}));
      }
    });
  }

  function renderMultipleChoice(button) {
    var control = document.getElementById(button.dataset.obReportMultiple);
    var selected = Array.from(control.selectedOptions, function (option) { return option.text; });
    var caption = selected.join(', ');
    button.textContent = caption || button.dataset.empty;
    button.title = button.textContent;
  }

  async function pickMultipleChoices(button) {
    var control = document.getElementById(button.dataset.obReportMultiple);
    var context = control.getAttribute('data-ref-choice-context');
    if (context) {
      var spec = JSON.parse(context);
      var sources = {};
      Object.keys(spec.sources || {}).forEach(function (name) {
        var input = control.form.elements.namedItem(spec.sources[name]);
        sources[name] = input ? input.value : '';
      });
      var selected = new Set(Array.from(control.selectedOptions, function (option) { return option.value; }));
      var query = new URLSearchParams({form_kind: spec.form_kind, form_entity: spec.form_entity,
        form: spec.form, element: spec.element, sources: JSON.stringify(sources), limit: '100'});
      var options = [];
      button.disabled = true;
      try {
        for (;;) {
          query.set('offset', String(options.length));
          var response = await fetch('/ui/_ref-options/' + encodeURIComponent(control.dataset.refEntity) + '?' + query);
          if (!response.ok) throw new Error('HTTP ' + response.status);
          var page = await response.json();
          options = options.concat(page.items.map(function (item) { return new Option(item._label, item.id, false, selected.has(item.id)); }));
          if (!page.items.length || options.length >= page.total) break;
        }
        var sameSources = Object.keys(sources).every(function (name) {
          var input = control.form.elements.namedItem(spec.sources[name]);
          return sources[name] === (input ? input.value : '');
        });
        if (!sameSources || !control.isConnected) return;
        control.replaceChildren.apply(control, options);
        renderMultipleChoice(button);
      } catch (_) {
        button.title = 'Не удалось загрузить список. Повторите выбор.';
        if (typeof window.toast === 'function') window.toast(button.title, 'err');
        return;
      } finally {
        button.disabled = false;
      }
    }
    var rows = Array.from(control.options, function (option) {
      return {id: option.value, checked: option.selected, data: {name: option.text}};
    });
    openItemPicker({
      columns: [{name: 'name', title: 'Наименование'}],
      rows: rows,
      config: {title: button.getAttribute('aria-label'), bulkChecks: true, valueList: true}
    }, null, null, null, function (result) {
      var selected = new Set(result.map(function (row) { return row.id; }));
      Array.from(control.options).forEach(function (option) { option.selected = selected.has(option.value); });
      control.dispatchEvent(new Event('change', {bubbles: true}));
      renderMultipleChoice(button);
      button.focus();
    });
  }

  function installSettingsTab() {
    var report = document.getElementById('ob-report-main-tab');
    var settings = document.getElementById('ob-report-settings-tab');
    if (!settings) return;
    var frame = document.getElementById('ob-report-settings-frame');
    var loadedURL = '';
    function toggle(active) {
      [report, settings].forEach(function (tab) {
        var selected = tab === active;
        tab.classList.toggle('active', selected);
        tab.setAttribute('aria-selected', String(selected));
        tab.tabIndex = selected ? 0 : -1;
        document.getElementById(tab.getAttribute('aria-controls')).hidden = !selected;
      });
      active.focus();
    }
    report.addEventListener('click', function () { toggle(report); });
    settings.addEventListener('click', async function () {
      var form = document.getElementById('ob-report-params');
      var control = form && form.elements.namedItem(frame.dataset.reportParameter);
      var url = new URL(frame.dataset.url, window.location.origin);
      url.searchParams.set('__ob_report_settings', '1');
      if (control && control.value) url.searchParams.set(frame.dataset.processorParameter, control.value);
      var next = url.pathname + url.search;
      toggle(settings);
      if (next === loadedURL) return;
      if (loadedURL && typeof window.obRequestFrameClose === 'function') {
        var decision = await window.obRequestFrameClose(frame, 'close');
        if (!decision || !decision.allowed || !window.obFinalizeFrameClose(frame, decision)) return;
      }
      loadedURL = next;
      frame.src = next;
    });
    settings.parentElement.addEventListener('keydown', function (event) {
      if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
      event.preventDefault();
      (event.key === 'Home' || (event.key !== 'End' && event.target === settings) ? report : settings).click();
    });
  }

  function rememberParams(form) {
    var config, saved;
    try {
      config = JSON.parse(form.dataset.obReportParamMemory);
      saved = JSON.parse(window.localStorage.getItem(config.key) || '{}');
    } catch (_) {
      return;
    }
    var explicit = new URLSearchParams(window.location.search);
    if (!explicit.has('__preset') && saved && typeof saved === 'object') {
      config.fields.forEach(function (name) {
        var control = form.elements.namedItem(name);
        if (!control || explicit.has(name) || !Object.prototype.hasOwnProperty.call(saved, name)) return;
        var value = saved[name];
        if (control.type === 'checkbox') {
          if (typeof value === 'boolean') control.checked = value;
          return;
        }
        if (typeof value !== 'string') return;
        if (control.type === 'select-one' && !Array.from(control.options).some(function (option) {
          return !option.disabled && option.value === value;
        })) return;
        control.value = value;
      });
      var period = form.querySelector('[data-ob-report-period]');
      if (period) {
        var start = period.querySelector('[data-ob-report-period-start]').value;
        var end = period.querySelector('[data-ob-report-period-end]').value;
        var button = period.querySelector('[data-ob-report-period-button]');
        button.querySelector('span').textContent = start && end ? start + ' — ' + end : button.dataset.emptyLabel;
      }
    }
    function save() {
      var values = Object.create(null);
      config.fields.forEach(function (name) {
        var control = form.elements.namedItem(name);
        if (control) values[name] = control.type === 'checkbox' ? control.checked : control.value;
      });
      try { window.localStorage.setItem(config.key, JSON.stringify(values)); } catch (_) {}
    }
    form.addEventListener('change', save);
    form.addEventListener('submit', save);
  }

  function init() {
    document.querySelectorAll('form[data-ob-report-param-memory]').forEach(function (form) {
      if (form.dataset && form.dataset.obReportParamMemory) rememberParams(form);
    });
    update(document);
    document.querySelectorAll('[data-ob-report-multiple]').forEach(function (button) {
      renderMultipleChoice(button);
      button.addEventListener('click', function () { pickMultipleChoices(button); });
      var control = document.getElementById(button.dataset.obReportMultiple);
      var context = control.getAttribute('data-ref-choice-context');
      if (context) {
        var sources = JSON.parse(context).sources || {};
        control.form.addEventListener('change', function (event) {
          if (!Object.values(sources).includes(event.target.name)) return;
          Array.from(control.options).forEach(function (option) { option.selected = false; });
          renderMultipleChoice(button);
        });
      }
    });
    installSettingsTab();
    document.querySelectorAll('[data-ob-report-sheets]').forEach(function (viewer) {
      var frame = viewer.querySelector('[data-ob-inline-tabular]');
      var buttons = viewer.querySelectorAll('[data-ob-report-sheet]');
      buttons.forEach(function (button) {
        button.addEventListener('click', function () {
          var source = button.dataset.obReportSheet;
          if (frame.getAttribute('src') === source) return;
          frame.src = source;
          frame.title = button.textContent;
          buttons.forEach(function (item) { item.setAttribute('aria-pressed', String(item === button)); });
        });
      });
    });
  }

  var variantDefault = 'data-ob-report-variant-defaults';
  var variantDefaultSelector = '[' + variantDefault + ']';

  function keepExplicitDate(event) {
    var control = event.target;
    if (control && control.hasAttribute && control.hasAttribute(variantDefault)) {
      control.removeAttribute(variantDefault);
    }
  }

  function changeVariantDates(event) {
    var select = event.target;
    if (!select || !select.form || !select.hasAttribute ||
        !select.hasAttribute('data-ob-report-variant-submit')) return;
    select.form.querySelectorAll(variantDefaultSelector).forEach(function (control) {
      var defaults = JSON.parse(control.getAttribute(variantDefault));
      var value = Object.prototype.hasOwnProperty.call(defaults, select.value) ? defaults[select.value] : defaults[''];
      if (typeof window.obSetDateInputValue !== 'function' || !window.obSetDateInputValue(control, value)) {
        control.value = value;
      }
    });
  }

  if (!window.obReportParamVisibilityInstalled) {
    window.obReportParamVisibilityInstalled = true;
    document.addEventListener('input', keepExplicitDate, true);
    document.addEventListener('change', function (event) {
      keepExplicitDate(event);
      changeVariantDates(event);
      uncheckExclusiveFlag(event.target);
    }, true);
    // Let the server resolve defaults for the selected variant. An edited or
    // explicitly cleared date remains a successful control.
    document.addEventListener('formdata', function (event) {
      if (!event.formData || !event.target.matches || !event.target.matches('[data-ob-report-params]')) return;
      event.target.querySelectorAll(variantDefaultSelector).forEach(function (control) {
        event.formData.delete(control.name);
      });
    }, true);
    document.addEventListener('change', function (event) {
      var control = event.target;
      if (control && control.hasAttribute && control.hasAttribute('data-report-reference-type')) {
        changeReferenceType(control);
      }
      if (control && control.form) update(control.form);
    });
  }
  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
}());
