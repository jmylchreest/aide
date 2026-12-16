import "./typography.js";
import "./palettes.js";

const params = new URLSearchParams(location.search);
const gallery = params.has("marks");
if (gallery || params.has("mark") || sessionStorage.getItem("aide-mark")) {
  const script = document.createElement("script");
  script.src = base + "marks.js";
  script.dataset.gallery = String(gallery);
  document.body.append(script);
} else {
  startWordmark();
}
