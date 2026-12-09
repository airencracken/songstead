// SPDX-License-Identifier: AGPL-3.0-or-later
(() => {
  let moving;
  let highlighted;

  function clearDropTarget() {
    highlighted?.classList.remove("playlist-drop-before", "playlist-drop-after");
    highlighted = undefined;
  }

  document.addEventListener("dragstart", (event) => {
    const grip = event.target.closest(".playlist-grip");
    if (!grip) return;
    moving = grip.closest("[data-playlist-track]");
    event.dataTransfer.effectAllowed = "move";
    event.dataTransfer.setData("text/plain", moving.id);
    moving.classList.add("playlist-dragging");
  });

  document.addEventListener("dragover", (event) => {
    const row = event.target.closest("[data-playlist-track]");
    clearDropTarget();
    if (!moving || !row || row === moving || row.parentElement !== moving.parentElement) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "move";
    const bounds = row.getBoundingClientRect();
    highlighted = row;
    row.classList.add(event.clientY < bounds.top + bounds.height / 2 ? "playlist-drop-before" : "playlist-drop-after");
  });

  document.addEventListener("drop", (event) => {
    if (!moving || !highlighted || event.target.closest("[data-playlist-track]") !== highlighted) return;
    event.preventDefault();
    const form = moving.querySelector("[data-playlist-move]");
    const direction = form.querySelector('input[name="direction"]');
    direction.disabled = false;
    direction.value = highlighted.classList.contains("playlist-drop-before") ? "before" : "after";
    form.elements.target.value = highlighted.id.slice("track-".length);
    form.submit();
  });

  document.addEventListener("dragend", () => {
    moving?.classList.remove("playlist-dragging");
    moving = undefined;
    clearDropTarget();
  });
})();
