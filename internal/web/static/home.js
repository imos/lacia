(() => {
  const contents = document.querySelector(".home-contents");
  if (!contents) return;

  const main = contents.parentElement;
  const header = document.querySelector("header.site");
  const entries = Array.from(contents.querySelectorAll("a"), link => ({
    link,
    section: document.getElementById(link.hash.slice(1)),
  })).filter(entry => entry.section);
  if (!entries.length) return;

  let current;
  let frame;
  let jump = location.hash;
  let jumpAtBottom = false;

  function update() {
    frame = undefined;
    main.style.setProperty("--home-header-height", `${header.getBoundingClientRect().height}px`);
    const root = document.scrollingElement;
    const offset = parseFloat(getComputedStyle(entries[0].section).scrollMarginTop);
    const last = entries[entries.length - 1];
    const bottom = root.scrollHeight - root.clientHeight;
    const atBottom = root.scrollTop >= bottom - 2;
    if (!atBottom && jumpAtBottom) jump = "";
    jumpAtBottom = false;
    let next = entries[0];
    for (const entry of entries) {
      if (entry.section.getBoundingClientRect().top <= offset + 2) next = entry;
    }
    // Several short sections can be visible together at the end of the page.
    // Honor the user's jump if the browser had to stop at that scroll limit.
    if (atBottom) {
      const fragment = entries.find(entry => entry.link.hash === jump);
      jumpAtBottom = !!fragment && fragment.section.getBoundingClientRect().top > offset + 2;
      if (jumpAtBottom) next = fragment;
      else if (bottom > 0) next = last;
    }

    if (next !== current) {
      current?.link.removeAttribute("aria-current");
      current = next;
      current.link.setAttribute("aria-current", "location");
    }
  }

  function schedule() {
    if (frame === undefined) frame = requestAnimationFrame(update);
  }

  const observer = new ResizeObserver(schedule);
  observer.observe(header);
  entries.forEach(({ section }) => observer.observe(section));
  addEventListener("scroll", schedule, { passive: true });
  addEventListener("resize", schedule);
  addEventListener("pageshow", schedule);
  addEventListener("hashchange", () => {
    jump = location.hash;
    jumpAtBottom = false;
    schedule();
  });
  contents.addEventListener("click", event => {
    const link = event.target.closest("a");
    if (link?.hash === location.hash && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey) {
      jump = link.hash;
      jumpAtBottom = false;
      schedule();
    }
  });
  update();
})();
