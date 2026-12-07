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
    document.addEventListener('DOMContentLoaded', function () { update(document); });
  } else {
    update(document);
  }
}());
