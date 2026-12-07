  // --- shared drawer geometry & tracker coordination -----------------------
  // The legacy top-pulled search sheet is retired in favor of the central
  // Command Search + Mini-Assistant modal. Keep drHeaderBottom, drMax, and
  // drAnnounce for tracker store drawers and gallery coordination.
  var drheader = doc.querySelector(".dwrap > .top");
  var drOpen = false;
  var drMode = "";

  function drHeaderBottom() {
    return drheader ? Math.max(0, Math.round(drheader.getBoundingClientRect().bottom)) : 0;
  }

  // One maximum for every tracker store sheet: from header bottom to above
  // the composer (or the viewport bottom when no composer is visible).
  function drMax() {
    var top = drHeaderBottom(), m = window.innerHeight - top, c = $("composer");
    if (visible(c)) m = Math.min(m, Math.round(c.getBoundingClientRect().top) - top - 40);
    return Math.max(0, m);
  }

  function drAnnounce() {
    doc.dispatchEvent(new CustomEvent("ws:drawer-open"));
  }

  function drSetOpen() {
    drOpen = false;
  }

  // Ensure --drhw is 0px so headers and tracker handles reserve no retired
  // search-handle gutter.
  if (doc.documentElement && doc.documentElement.style) {
    doc.documentElement.style.setProperty("--drhw", "0px");
  }
