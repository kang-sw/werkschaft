/* Werkschaft landing v2 — Docs TOC scrollspy controller. */
(function () {
  'use strict';
  window.WsDocs = function () {
    var sections = Array.prototype.slice.call(document.querySelectorAll('.doc-sec[id]'));
    var tocLinks = Array.prototype.slice.call(document.querySelectorAll('.doc-toc a, .doc-mtoc a'));
    if (!sections.length || !tocLinks.length) return { render: function () {} };

    var activeId = sections[0].id;
    var rafId = 0;

    function setActive(id) {
      if (!id) return;
      activeId = id;
      tocLinks.forEach(function (a) {
        var match = a.getAttribute('href') === '#' + id;
        a.classList.toggle('is-active', match);
        if (match) a.setAttribute('aria-current', 'location');
        else a.removeAttribute('aria-current');
      });
    }

    function compute() {
      rafId = 0;
      var nav = document.getElementById('site-nav');
      var offset = (nav ? nav.getBoundingClientRect().height : 56) + 90;
      var current = sections[0].id;
      for (var i = 0; i < sections.length; i++) {
        if (sections[i].getBoundingClientRect().top <= offset) current = sections[i].id;
      }
      if (window.innerHeight + window.scrollY >= document.documentElement.scrollHeight - 24) {
        current = sections[sections.length - 1].id;
      }
      if (current !== activeId) setActive(current);
    }

    function schedule() {
      if (!rafId) rafId = window.requestAnimationFrame(compute);
    }

    window.addEventListener('scroll', schedule, { passive: true });
    window.addEventListener('resize', schedule, { passive: true });
    setActive(sections[0].id);
    compute();

    return { render: function () {} };
  };
})();
