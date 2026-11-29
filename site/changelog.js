/* Werkschaft landing v2 — Mechanically Parsed Changelog UI + EN/KO Chrome. */
(function () {
  'use strict';

  var EN = {
    "cl.title": "Changelog — Werkschaft Releases",
    "cl.kicker": "Release Timeline · Git Tags",
    "cl.h1": "Changelog",
    "cl.lead": "Generated mechanically from Git release tags (refs/tags/v*) and first-parent commits so every listed change links directly to its repository commit.",
    "cl.gh.rel": "GitHub Releases",
    "cl.gh.arch": "CHANGELOG.md Archive",
    "cl.meta.latest": "Latest",
    "cl.meta.tags": "{n} releases",
    "cl.meta.updated": "Updated {d}",
    "cl.cat.aria": "Filter by change category",
    "cl.cat.all": "All",
    "cl.cat.feat": "Features",
    "cl.cat.fix": "Fixes",
    "cl.cat.perf": "Performance",
    "cl.cat.docs": "Workflow & Docs",
    "cl.kind.aria": "Filter by release type",
    "cl.kind.all": "All releases",
    "cl.kind.minor": "Minor",
    "cl.kind.patch": "Patch",
    "cl.search.aria": "Search commits and scopes",
    "cl.search.ph": "Filter scope, commit, or tag…",
    "cl.search.clear": "Clear search",
    "cl.status": "Showing {r} releases · {c} commits",
    "cl.badge.latest": "Latest",
    "cl.badge.minor": "Minor",
    "cl.badge.patch": "Patch",
    "cl.grp.feat": "Features",
    "cl.grp.fix": "Fixes",
    "cl.grp.perf": "Performance",
    "cl.grp.docs": "Workflow & Docs",
    "cl.grp.other": "Other Changes",
    "cl.stat.feat": "+{n} feat",
    "cl.stat.fix": "{n} fix",
    "cl.stat.perf": "{n} perf",
    "cl.stat.docs": "{n} docs",
    "cl.stat.other": "{n} other",
    "cl.empty.t": "No matching releases or commits",
    "cl.empty.p": "Try clearing the search query or switching back to all categories.",
    "cl.empty.reset": "Reset filters",
    "cl.nodata.t": "Release index unavailable",
    "cl.nodata.p": "The generated changelog-data.js bundle was not loaded in this preview. Browse tagged releases directly on GitHub."
  };

  var KO = {
    "cl.title": "변경사항 — Werkschaft 릴리스",
    "cl.kicker": "릴리스 타임라인 · Git 태그",
    "cl.h1": "변경사항",
    "cl.lead": "Git 릴리스 태그(refs/tags/v*)와 first-parent 커밋에서 기계적으로 생성된 타임라인으로, 모든 항목이 저장소 커밋에 직접 연결됩니다.",
    "cl.gh.rel": "GitHub 릴리스",
    "cl.gh.arch": "CHANGELOG.md 아카이브",
    "cl.meta.latest": "최신",
    "cl.meta.tags": "릴리스 {n}건",
    "cl.meta.updated": "갱신 {d}",
    "cl.cat.aria": "변경 유형 필터",
    "cl.cat.all": "전체",
    "cl.cat.feat": "기능",
    "cl.cat.fix": "수정",
    "cl.cat.perf": "성능",
    "cl.cat.docs": "워크플로·문서",
    "cl.kind.aria": "릴리스 종류 필터",
    "cl.kind.all": "전체 릴리스",
    "cl.kind.minor": "마이너",
    "cl.kind.patch": "패치",
    "cl.search.aria": "커밋 및 스코프 검색",
    "cl.search.ph": "스코프, 커밋, 태그 검색…",
    "cl.search.clear": "검색어 지우기",
    "cl.status": "릴리스 {r}건 · 커밋 {c}건 표시",
    "cl.badge.latest": "최신",
    "cl.badge.minor": "마이너",
    "cl.badge.patch": "패치",
    "cl.grp.feat": "기능",
    "cl.grp.fix": "수정",
    "cl.grp.perf": "성능",
    "cl.grp.docs": "워크플로 · 문서",
    "cl.grp.other": "기타 변경",
    "cl.stat.feat": "+{n} 기능",
    "cl.stat.fix": "{n} 수정",
    "cl.stat.perf": "{n} 성능",
    "cl.stat.docs": "{n} 문서",
    "cl.stat.other": "{n} 기타",
    "cl.empty.t": "일치하는 릴리스 또는 커밋 없음",
    "cl.empty.p": "검색어를 비우거나 전체 카테고리로 되돌려 확인하세요.",
    "cl.empty.reset": "필터 초기화",
    "cl.nodata.t": "릴리스 인덱스 미로드",
    "cl.nodata.p": "생성된 changelog-data.js 번들을 불러오지 못했습니다. GitHub 릴리스 페이지에서 태그별 변경 이력을 바로 확인할 수 있습니다."
  };

  if (window.WS_I18N && window.WS_I18N.dict) {
    Object.keys(EN).forEach(function (k) { window.WS_I18N.dict.en[k] = EN[k]; });
    Object.keys(KO).forEach(function (k) { window.WS_I18N.dict.ko[k] = KO[k]; });
  }

  function esc(s) {
    return String(s == null ? '' : s)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;');
  }

  var GROUP_ORDER = ['feat', 'fix', 'perf', 'docs', 'other'];

  window.WsChangelog = function (getT) {
    var root = document.getElementById('cl-timeline');
    if (!root) return { render: function () {} };

    var metaEl = document.getElementById('cl-meta');
    var statusEl = document.getElementById('cl-status');
    var searchEl = document.getElementById('cl-search');
    var clearEl = document.getElementById('cl-clear');
    var catBtns = Array.prototype.slice.call(document.querySelectorAll('.cl-cat'));
    var kindBtns = Array.prototype.slice.call(document.querySelectorAll('.cl-kind'));

    var state = { cat: 'all', kind: 'all', q: '' };

    function allowedGroups(cat) {
      if (cat === 'all') return GROUP_ORDER;
      if (cat === 'docs') return ['docs', 'other'];
      return [cat];
    }

    function matchesQuery(item, q) {
      if (!q) return true;
      var hay = ((item.scope || '') + ' ' + (item.subject || '') + ' ' + (item.hash || '')).toLowerCase();
      return hay.indexOf(q) !== -1;
    }

    function renderMeta(data, t) {
      if (!metaEl) return;
      if (!data || !Array.isArray(data.releases) || !data.releases.length) {
        metaEl.innerHTML = '<span>refs/tags/v*</span>';
        return;
      }
      var parts = [];
      if (data.latestTag) {
        parts.push('<span>' + esc(t('cl.meta.latest')) + ' <strong>' + esc(data.latestTag) + '</strong></span>');
      }
      parts.push('<span>' + esc(t('cl.meta.tags', { n: data.totalTags || data.releases.length })) + '</span>');
      if (data.generatedAt) {
        parts.push('<span>' + esc(t('cl.meta.updated', { d: data.generatedAt })) + '</span>');
      }
      metaEl.innerHTML = parts.join('');
    }

    function renderStats(rel, t) {
      var st = rel.stats || {};
      var chips = [];
      if (st.feat) chips.push('<span class="st-feat">' + esc(t('cl.stat.feat', { n: st.feat })) + '</span>');
      if (st.fix) chips.push('<span>' + esc(t('cl.stat.fix', { n: st.fix })) + '</span>');
      if (st.perf) chips.push('<span class="st-ok">' + esc(t('cl.stat.perf', { n: st.perf })) + '</span>');
      if (st.docs) chips.push('<span>' + esc(t('cl.stat.docs', { n: st.docs })) + '</span>');
      if (st.other) chips.push('<span>' + esc(t('cl.stat.other', { n: st.other })) + '</span>');
      return chips.join('');
    }

    function render() {
      var t = getT();
      var data = window.WS_CHANGELOG;
      var repoUrl = (data && typeof data.repoUrl === 'string' && /^https:\/\//i.test(data.repoUrl)) ? data.repoUrl : 'https://github.com/kang-sw/werkschaft';
      renderMeta(data, t);

      catBtns.forEach(function (b) { b.setAttribute('aria-pressed', String(b.dataset.cat === state.cat)); });
      kindBtns.forEach(function (b) { b.setAttribute('aria-pressed', String(b.dataset.kind === state.kind)); });
      if (clearEl) clearEl.hidden = !state.q;

      if (!data || !Array.isArray(data.releases) || !data.releases.length) {
        if (statusEl) statusEl.textContent = '';
        root.innerHTML =
          '<div class="cl-empty">' +
            '<h3>' + esc(t('cl.nodata.t')) + '</h3>' +
            '<p>' + esc(t('cl.nodata.p')) + '</p>' +
            '<div class="cl-empty-act">' +
              '<a class="btn btn-soft" href="' + esc(repoUrl) + '/releases" target="_blank" rel="noopener">' + esc(t('cl.gh.rel')) + '</a>' +
            '</div>' +
          '</div>';
        return;
      }

      var q = state.q.trim().toLowerCase();
      var groupsWanted = allowedGroups(state.cat);
      var shownReleases = 0;
      var shownCommits = 0;
      var html = [];

      data.releases.forEach(function (rel, idx) {
        if (state.kind !== 'all' && rel.kind !== state.kind) return;

        var relHeaderMatch = q && (
          String(rel.tag || '').toLowerCase().indexOf(q) !== -1 ||
          String(rel.summary || '').toLowerCase().indexOf(q) !== -1 ||
          String(rel.date || '').toLowerCase().indexOf(q) !== -1
        );

        var relGroups = rel.groups || {};
        var matchedBlocks = [];
        var relCommitCount = 0;

        groupsWanted.forEach(function (gk) {
          var list = Array.isArray(relGroups[gk]) ? relGroups[gk] : [];
          var filtered = (!q || relHeaderMatch) ? list : list.filter(function (c) { return matchesQuery(c, q); });
          if (filtered.length) {
            relCommitCount += filtered.length;
            matchedBlocks.push({ key: gk, items: filtered });
          }
        });

        if (!matchedBlocks.length && !(relHeaderMatch && state.cat === 'all')) return;

        shownReleases++;
        shownCommits += relCommitCount;

        var isLatest = idx === 0 || (data.latestTag && rel.tag === data.latestTag);
        var kindBadge = rel.kind === 'minor'
          ? '<span class="cl-badge is-minor">' + esc(t('cl.badge.minor')) + '</span>'
          : '<span class="cl-badge">' + esc(t('cl.badge.patch')) + '</span>';
        var latestBadge = isLatest
          ? '<span class="cl-badge is-latest">' + esc(t('cl.badge.latest')) + '</span>'
          : '';

        var blocksHtml = matchedBlocks.map(function (b) {
          var rows = b.items.map(function (c) {
            var scope = c.scope ? '<span class="cl-scope">' + esc(c.scope) + '</span>' : '';
            var hash = c.hash
              ? '<a class="cl-cm-hash" href="' + esc(repoUrl) + '/commit/' + esc(encodeURIComponent(c.hash)) + '" target="_blank" rel="noopener">' + esc(c.hash.slice(0, 7)) + '</a>'
              : '';
            return '<li class="cl-cm"><span class="cl-cm-main">' + scope + '<span class="cl-subj">' + esc(c.subject) + '</span></span>' + hash + '</li>';
          }).join('');
          return '<div class="cl-grp">' +
            '<h4 class="cl-grp-h' + (b.key === 'feat' ? ' is-feat' : '') + '">' + esc(t('cl.grp.' + b.key)) + '</h4>' +
            '<ul class="cl-commits">' + rows + '</ul>' +
          '</div>';
        }).join('');

        var commitLink = rel.commit
          ? '<a class="cl-hash" href="' + esc(repoUrl) + '/commit/' + esc(encodeURIComponent(rel.commit)) + '" target="_blank" rel="noopener">' + esc(rel.commit.slice(0, 7)) + '</a>'
          : '';

        var statsHtml = renderStats(rel, t);
        var summaryHtml = rel.summary ? '<p class="cl-sum">' + esc(rel.summary) + '</p>' : '';

        html.push(
          '<article class="cl-rel' + (isLatest ? ' is-latest' : '') + '">' +
            '<div class="cl-rail">' +
              '<div class="cl-tag-row">' +
                '<a class="cl-tag" href="' + esc(repoUrl) + '/releases/tag/' + esc(encodeURIComponent(rel.tag)) + '" target="_blank" rel="noopener">' + esc(rel.tag) + '</a>' +
                latestBadge + kindBadge +
              '</div>' +
              '<time class="cl-date" datetime="' + esc(rel.date) + '">' + esc(rel.date) + '</time>' +
              commitLink +
            '</div>' +
            '<div class="cl-card">' +
              '<div class="cl-card-hd">' +
                summaryHtml +
                (statsHtml ? '<div class="cl-stats">' + statsHtml + '</div>' : '') +
              '</div>' +
              '<div class="cl-groups">' + blocksHtml + '</div>' +
            '</div>' +
          '</article>'
        );
      });

      if (statusEl) statusEl.textContent = t('cl.status', { r: shownReleases, c: shownCommits });

      if (!html.length) {
        root.innerHTML =
          '<div class="cl-empty">' +
            '<h3>' + esc(t('cl.empty.t')) + '</h3>' +
            '<p>' + esc(t('cl.empty.p')) + '</p>' +
            '<div class="cl-empty-act">' +
              '<button type="button" class="btn btn-soft" id="cl-reset-btn">' + esc(t('cl.empty.reset')) + '</button>' +
            '</div>' +
          '</div>';
        var resetBtn = document.getElementById('cl-reset-btn');
        if (resetBtn) {
          resetBtn.addEventListener('click', function () {
            state.cat = 'all';
            state.kind = 'all';
            state.q = '';
            if (searchEl) searchEl.value = '';
            render();
          });
        }
        return;
      }

      root.innerHTML = html.join('');
    }

    catBtns.forEach(function (b) {
      b.addEventListener('click', function () {
        state.cat = b.dataset.cat;
        render();
      });
    });

    kindBtns.forEach(function (b) {
      b.addEventListener('click', function () {
        state.kind = b.dataset.kind;
        render();
      });
    });

    if (searchEl) {
      searchEl.addEventListener('input', function () {
        state.q = searchEl.value;
        render();
      });
    }

    if (clearEl) {
      clearEl.addEventListener('click', function () {
        state.q = '';
        if (searchEl) {
          searchEl.value = '';
          searchEl.focus();
        }
        render();
      });
    }

    return { render: render };
  };
})();
