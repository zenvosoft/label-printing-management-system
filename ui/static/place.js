"use strict";
// A click on the label drawing fills in the upper left corner of the element.
(() => {
  const place = document.getElementById("place");
  const form = document.getElementById("element");
  if (!place || !form) return;
  place.addEventListener("click", (event) => {
    const box = place.querySelector("svg").getBoundingClientRect();
    const at = (from, size, mm) => Math.max(0, Math.round(((from / size) * mm) * 2) / 2);
    form.elements.x.value = at(event.clientX - box.left, box.width, Number(place.dataset.w));
    form.elements.y.value = at(event.clientY - box.top, box.height, Number(place.dataset.h));
  });
})();
