export function initEntryBulk(sbT) {
  var form = document.querySelector('[data-entries-bulk]');
  if (!form) { return; }
  var all = document.querySelector('[data-bulk-all]');
  var items = document.querySelectorAll('[data-bulk-item]');
  var select = form.querySelector('select[name="bulk_action"]');

  function checkedCount() {
    var n = 0;
    for (var i = 0; i < items.length; i++) {
      if (items[i].checked) { n++; }
    }
    return n;
  }

  function syncAll() {
    if (!all) { return; }
    var n = checkedCount();
    all.checked = n > 0 && n === items.length;
    all.indeterminate = n > 0 && n < items.length;
  }

  if (all) {
    all.addEventListener('change', function () {
      for (var i = 0; i < items.length; i++) {
        items[i].checked = all.checked;
      }
      syncAll();
    });
  }
  for (var i = 0; i < items.length; i++) {
    items[i].addEventListener('change', syncAll);
  }

  form.addEventListener('submit', function (ev) {
    if (select && select.value === 'delete') {
      if (!window.confirm(sbT('js.entries.bulk.confirmDelete', checkedCount()))) {
        ev.preventDefault();
      }
    }
  });
}
