// Copy buttons: one for a whole Markdown source, and one on each code block
// of a rendered document.
function setUpCopy(button, readText) {
  var label = button.textContent;
  var reset;
  button.addEventListener("click", async function () {
    var delay = 1500;
    try {
      await navigator.clipboard.writeText(readText());
      button.textContent = "コピーしました";
    } catch {
      button.textContent = "文字を選んでコピーしてください";
      delay = 2500;
    }
    clearTimeout(reset);
    reset = setTimeout(function () { button.textContent = label; }, delay);
  });
}
document.querySelectorAll("button.copy[data-copy]").forEach(function (button) {
  setUpCopy(button, function () {
    return document.querySelector(button.dataset.copy).textContent;
  });
});
document.querySelectorAll(".markdown pre").forEach(function (pre) {
  var button = document.createElement("button");
  button.type = "button";
  button.className = "copy on-code";
  button.textContent = "コピー";
  setUpCopy(button, function () {
    return (pre.querySelector("code") || pre).textContent;
  });
  var box = document.createElement("div");
  box.className = "code";
  pre.replaceWith(box);
  box.append(button, pre);
});

// The chat follows new replies, and sends without leaving the page. Without
// this script, the form is posted and the page is shown again.
document.querySelectorAll("[data-chat-feed]").forEach(function (log) {
  var section = log.closest("section");
  var form = section.querySelector("form");
  var state = section.querySelector("[data-chat-state]");
  var tag = "";
  var timer;
  var running = false;
  var again = false;
  var sent = { text: "", id: "" };

  function atEnd() {
    return log.scrollHeight - log.scrollTop - log.clientHeight < 40;
  }
  function toEnd() {
    log.scrollTop = log.scrollHeight;
  }
  async function refresh() {
    if (running) {
      again = true;
      return;
    }
    running = true;
    clearTimeout(timer);
    try {
      var answer = await fetch(log.dataset.chatFeed, {
        headers: tag ? { "If-None-Match": tag } : {},
        cache: "no-store",
        redirect: "error",
      });
      if (answer.status === 200 && answer.headers.get("ETag")) {
        var follow = atEnd();
        log.innerHTML = await answer.text();
        tag = answer.headers.get("ETag");
        if (follow) toEnd();
      } else if (answer.status !== 304) {
        throw new Error();
      }
      if (state.dataset.lost) {
        delete state.dataset.lost;
        state.textContent = "";
      }
    } catch {
      state.dataset.lost = "1";
      state.textContent = "新しい返事を読めませんでした。つながらないときは、画面を読み直してください。";
    }
    running = false;
    if (again) {
      again = false;
      refresh();
    } else if (!document.hidden) {
      timer = setTimeout(refresh, 4000);
    }
  }
  document.addEventListener("visibilitychange", function () {
    if (!document.hidden) refresh();
  });

  var text = form.elements.text;
  var button = form.querySelector("button");
  text.addEventListener("keydown", function (event) {
    if (event.key === "Enter" && (event.ctrlKey || event.metaKey) && !event.isComposing) form.requestSubmit();
  });
  form.addEventListener("submit", async function (event) {
    event.preventDefault();
    if (button.disabled) return;
    var words = text.value;
    if (!words.trim()) return;
    if (sent.text !== words) {
      // The same words keep their name, so that a second try is received once.
      sent = { text: words, id: "chat-" + Date.now().toString(36) + "-" + Math.random().toString(36).slice(2, 12).padEnd(10, "0") };
    }
    button.disabled = true;
    state.textContent = "";
    try {
      var answer = await fetch(form.action, {
        method: "POST",
        body: new URLSearchParams({ text: words, id: sent.id, async: "1" }),
        redirect: "error",
      });
      if (answer.status !== 204) throw new Error();
      sent = { text: "", id: "" };
      if (text.value === words) text.value = "";
      toEnd();
      await refresh();
      toEnd();
    } catch {
      state.textContent = "送れたか確かめられませんでした。同じ文のまま、もう1度送ってください。";
    }
    button.disabled = false;
  });

  toEnd();
  refresh();
});
