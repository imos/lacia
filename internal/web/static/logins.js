// While a sign-in goes on, the page reloads itself every few seconds to
// show what the command printed, unless the owner is typing. A field still
// holding what the page filled in does not count as typing.
(() => {
  if (!document.querySelector('[data-running]')) return;
  setInterval(() => {
    const typing = [...document.querySelectorAll('input')].some((i) => i.value !== i.defaultValue && i.type !== 'email');
    if (typing || document.activeElement?.tagName === 'INPUT') return;
    location.reload();
  }, 3000);
})();

// The ID of a new profile starts as the kind chosen ("codex"). Choosing
// another kind puts that kind in its place, while the ID is still empty or
// the kind; an ID the owner wrote keeps its name and changes only the kind
// before the first "-", so that what was typed is not lost.
(() => {
  const kind = document.querySelector('.login-profile select[name="kind"]');
  const id = document.querySelector('.login-profile input[name="id"]');
  if (!kind || !id) return;
  const kinds = [...kind.options].map((o) => o.value);
  let last = kind.value;
  kind.addEventListener('change', () => {
    const value = id.value.trim();
    if (value === '' || kinds.includes(value)) {
      id.value = kind.value;
    } else if (value.startsWith(last + '-')) {
      id.value = kind.value + value.slice(last.length);
    }
    last = kind.value;
  });
})();
