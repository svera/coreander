"use strict";

/**
 * Pins the search filters sidebar when the column would scroll under the navbar.
 * Uses the column's position (not the sticky element's) so we pin before the sticky "unsticks".
 */
(function () {
  const NAVBAR_CLEARANCE_PX = 96; // 6rem – keep below fixed navbar
  // Pinning must only apply at the >=xl breakpoint, where the sidebar is a static
  // column. Below xl it may be a Bootstrap .offcanvas-xl drawer instead, whose own
  // fixed positioning while hidden/sliding must not be fought with inline styles.
  const pinMediaQuery = window.matchMedia("(min-width: 1200px)");

  const sticky = document.querySelector("#search-filters-sidebar-col .search-filters-sidebar-sticky");
  if (!sticky) return;

  const column = document.getElementById("search-filters-sidebar-col");
  if (!column) return;

  let ticking = false;

  function clearPin() {
    sticky.classList.remove("is-pinned");
    sticky.style.top = "";
    sticky.style.left = "";
    sticky.style.width = "";
    column.style.minHeight = "";
  }

  function updatePin() {
    if (!pinMediaQuery.matches || window.getComputedStyle(column).display === "none") {
      clearPin();
      ticking = false;
      return;
    }
    const colRect = column.getBoundingClientRect();
    const stickyRect = sticky.getBoundingClientRect();

    if (colRect.top < NAVBAR_CLEARANCE_PX) {
      if (!sticky.classList.contains("is-pinned")) {
        sticky.classList.add("is-pinned");
        column.style.minHeight = `${stickyRect.height}px`;
      }
      sticky.style.top = `${NAVBAR_CLEARANCE_PX}px`;
      sticky.style.left = `${colRect.left}px`;
      sticky.style.width = `${colRect.width}px`;
    } else {
      if (sticky.classList.contains("is-pinned")) clearPin();
    }
    ticking = false;
  }

  function onScrollOrResize() {
    if (ticking) return;
    ticking = true;
    requestAnimationFrame(updatePin);
  }

  // The page scroll container is body, not the window.
  document.body.addEventListener("scroll", onScrollOrResize, { passive: true });
  window.addEventListener("scroll", onScrollOrResize, { passive: true });
  window.addEventListener("resize", onScrollOrResize);
  document.body.addEventListener("htmx:afterSwap", (event) => {
    if (event.detail.target.id !== "list") return;
    if (document.querySelector("#list .search-empty-state") && typeof bootstrap !== "undefined") {
      document.querySelectorAll("#search-filters-sidebar-col .offcanvas-xl.show")
        .forEach((drawer) => bootstrap.Offcanvas.getInstance(drawer)?.hide());
    }
    if (pinMediaQuery.matches && event.detail.requestConfig?.triggeringEvent?.detail?.coreanderScrollToResults) {
      const header = document.querySelector("#list-header, #author-list-header, #series-list-header, #highlight-list-header");
      if (header) {
        document.body.scrollTo({
          top: document.body.scrollTop + header.getBoundingClientRect().top - NAVBAR_CLEARANCE_PX,
          behavior: "instant",
        });
      }
    }
    onScrollOrResize();
  });

  // Initial check (e.g. refresh at bottom of page)
  updatePin();
})();
