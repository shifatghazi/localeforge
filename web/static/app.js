/* LocaleForge review UI: jQuery + DataTables (server-side processing). */
$(function () {
  const project = () => encodeURIComponent($('#project').val().trim() || 'ui');
  const locale = () => $('#locale').val();
  const api = (path) => `/api/projects/${project()}${path}`;

  const esc = (s) => $('<div>').text(s ?? '').html();
  const badge = {
    missing: 'secondary', suggested: 'info', draft: 'warning', approved: 'success', rejected: 'danger',
  };

  function toast(msg, kind = 'success') {
    $('#toast').attr('class', `alert alert-${kind}`).text(msg);
    clearTimeout(toast.t);
    toast.t = setTimeout(() => $('#toast').addClass('d-none'), 5000);
  }

  function issuesHtml(issues) {
    return (issues || []).map((i) =>
      `<div class="issue text-${i.severity === 'error' ? 'danger' : 'warning-emphasis'}">⚠ ${esc(i.message)}</div>`
    ).join('');
  }

  // Column order must match dataTablesColumns in internal/api/api.go.
  const table = $('#strings').DataTable({
    serverSide: true,
    processing: true,
    pageLength: 25,
    order: [[0, 'asc']],
    ajax: {
      url: api('/strings'),
      data: (d) => { d.locale = locale(); d.status = $('#status').val(); },
      error: (xhr) => toast(xhr.responseJSON?.error || 'Failed to load strings', 'danger'),
    },
    columns: [
      { data: 'id', width: '3rem' },
      { data: 'context', render: (v, _, r) => `${esc(v)}<div class="meta">${esc(r.comment)}</div>` },
      {
        data: 'source',
        render: (v, _, r) => `<div class="source">${esc(v)}</div>` +
          (r.max_len ? `<div class="meta">${[...v].length}/${r.max_len} chars</div>` : ''),
      },
      {
        data: 'translation', orderable: false,
        render: (t, _, r) => {
          const text = t ? t.text : '';
          const limit = r.max_len ? `<div class="meta"><span class="count">${[...text].length}</span>/${r.max_len} chars</div>` : '';
          return `<textarea class="form-control translation" rows="2" data-id="${r.id}" data-max="${r.max_len || 0}">${esc(text)}</textarea>` +
            limit + (t ? `<div class="meta">via ${esc(t.origin)}</div>` + issuesHtml(t.issues) : '');
        },
      },
      {
        data: 'translation', name: 'status',
        render: (t) => { const s = t ? t.status : 'missing'; return `<span class="badge text-bg-${badge[s]}">${s}</span>`; },
      },
      {
        data: null, orderable: false, width: '9rem',
        render: (_, __, r) => `<div class="btn-group-vertical btn-group-sm w-100">
            <button class="btn btn-outline-primary act-suggest" data-id="${r.id}">Suggest</button>
            <button class="btn btn-outline-success act-approve" data-id="${r.id}">Approve</button>
            <button class="btn btn-outline-danger act-reject" data-id="${r.id}">Reject</button>
          </div>`,
      },
    ],
  });

  function refresh() {
    table.ajax.reload(null, false);
    loadReport();
  }

  function loadReport() {
    $.getJSON(api('/report')).done((rep) => {
      const h = (rep.locales || []).find((l) => l.locale === locale());
      $('#h-coverage').text(h ? `${Math.round(h.coverage * 100)}%` : '–');
      $('#h-approved').text(h ? `${h.approved} / ${h.total}` : '–');
      $('#h-review').text(h ? h.suggested + h.draft : '–');
      $('#h-qa').text(h ? h.qa_errors : '–');
      $('#h-ready').text(h ? (h.release_ready ? 'Yes' : 'No') : '–');
      const a = rep.automation;
      $('#h-firstpass').text(a && a.suggestions ? `${Math.round(a.first_pass_rate * 100)}%` : '–');
    });
    $('#export-ts').attr('href', api(`/export?format=ts&locale=${locale()}`));
    $('#export-xliff').attr('href', api(`/export?format=xliff&locale=${locale()}`));
  }

  // Live character counter against the UI length budget.
  $('#strings').on('input', 'textarea.translation', function () {
    const n = [...this.value].length, max = +$(this).data('max');
    const $c = $(this).siblings('.meta').find('.count').text(n);
    $c.toggleClass('text-danger fw-bold', max > 0 && n > max);
  });

  $('#strings').on('click', '.act-suggest', function () {
    const $b = $(this).prop('disabled', true).text('…');
    $.post(api(`/strings/${$(this).data('id')}/suggest?locale=${locale()}`))
      .done((s) => toast(`Suggested in ${s.attempts} attempt(s) using ${(s.memory || []).length} memory match(es)`))
      .fail((x) => toast(x.responseJSON?.error || 'Suggest failed', 'danger'))
      .always(() => { $b.prop('disabled', false).text('Suggest'); refresh(); });
  });

  function review(id, status) {
    const text = $(`textarea[data-id="${id}"]`).val();
    $.ajax({
      url: api(`/strings/${id}/translations/${locale()}`),
      method: 'PUT', contentType: 'application/json',
      data: JSON.stringify({ text, status }),
    }).done(() => { toast(`String ${id} ${status}`); refresh(); })
      .fail((x) => {
        const issues = (x.responseJSON?.issues || []).map((i) => i.message).join('; ');
        toast(`${x.responseJSON?.error || 'Review failed'}${issues ? ': ' + issues : ''}`, 'danger');
      });
  }
  $('#strings').on('click', '.act-approve', function () { review($(this).data('id'), 'approved'); });
  $('#strings').on('click', '.act-reject', function () { review($(this).data('id'), 'rejected'); });

  $('#upload').on('submit', function (e) {
    e.preventDefault();
    const fd = new FormData(this);
    $.ajax({ url: api('/import'), method: 'POST', data: fd, processData: false, contentType: false })
      .done((r) => {
        toast(`Imported ${r.units} strings (${r.translations} translations, locale ${r.locale || 'n/a'})`);
        if (r.locale && $(`#locale option[value="${r.locale}"]`).length === 0) $('#locale').append(new Option(r.locale, r.locale));
        if (r.locale) $('#locale').val(r.locale);
        refresh();
      })
      .fail((x) => toast(x.responseJSON?.error || 'Import failed', 'danger'));
  });

  $('#pretranslate').on('click', function () {
    const $b = $(this).prop('disabled', true);
    $.post(api(`/pretranslate?locale=${locale()}&limit=100`))
      .done((r) => toast(`Pre-translated ${r.attempted}: ${r.clean} clean, ${r.needs_work} need review`))
      .fail((x) => toast(x.responseJSON?.error || 'Pre-translate failed', 'danger'))
      .always(() => { $b.prop('disabled', false); refresh(); });
  });

  $('#locale, #status').on('change', refresh);
  $('#project').on('change', () => { table.ajax.url(api('/strings')); refresh(); });
  function useProject(name) {
    $('#project').val(name);
    table.ajax.url(api('/strings'));
    refresh();
  }

  // Sandbox mode: each visitor edits a private copy of the sample project.
  const SANDBOX_KEY = 'localeforge-sandbox';
  function newSandbox() {
    return $.post('/api/sandbox').done((r) => {
      try { localStorage.setItem(SANDBOX_KEY, r.project); } catch (e) { /* storage unavailable */ }
      $('#locale').val('de-DE');
      useProject(r.project);
    }).fail((x) => toast(x.responseJSON?.error || 'Could not create a sandbox', 'danger'));
  }
  function startSandbox() {
    $('#sandbox').removeClass('d-none');
    let saved = null;
    try { saved = localStorage.getItem(SANDBOX_KEY); } catch (e) { /* storage unavailable */ }
    if (!saved) return newSandbox();
    // Reuse the visitor's sandbox if it still exists.
    $.getJSON(`/api/projects/${encodeURIComponent(saved)}/report`)
      .done((rep) => ((rep.locales || []).length ? useProject(saved) : newSandbox()))
      .fail(newSandbox);
  }
  $('#sandbox-reset').on('click', newSandbox);

  $.getJSON('/api/config').done((c) => {
    if (c.sandbox) startSandbox();
    else if (c.read_only_public) $('#readonly').removeClass('d-none');
  });
  loadReport();
});
