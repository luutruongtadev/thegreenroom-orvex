const $ = (s) => document.querySelector(s);
for (const a of document.querySelectorAll("[data-repo]"))
  a.href =
    "https://github.com/luutruongtadev/thegreenroom-orvex" + a.dataset.repo;
for (const b of document.querySelectorAll("[data-img]"))
  b.onclick = () => {
    for (const t of document.querySelectorAll("[data-img]"))
      t.setAttribute("aria-pressed", String(t === b));
    $("#screen").href = $("#screen img").src = b.dataset.img + ".png";
    $("#screen img").alt =
      "Orvex " + b.querySelector("b").textContent + " screenshot";
  };
$("#copy").onclick = async () => {
  try {
    await navigator.clipboard.writeText($("#commands").textContent);
    $("#copy").textContent = "Copied";
  } catch {
    const r = document.createRange();
    r.selectNodeContents($("#commands"));
    window.getSelection().removeAllRanges();
    window.getSelection().addRange(r);
    $("#copy").textContent = "Select and copy";
  }
  setTimeout(() => ($("#copy").textContent = "Copy commands"), 2200);
};
function mount(report) {
  let current = report.Cases.find((c) => c.ID === "25M"),
    version = "After";
  const buttons = report.Cases.map((c) => {
    const b = document.createElement("button");
    b.textContent = c.ID;
    b.onclick = () => {
      current = c;
      draw();
    };
    $("#amounts").append(b);
    return b;
  });
  for (const v of ["Before", "After"])
    $("#" + v.toLowerCase()).onclick = () => {
      version = v;
      draw();
    };
  function draw() {
    const record = current[version],
      review = record.Path.includes("Manager"),
      bad = !!record.Missing?.length;
    buttons.forEach((b) =>
      b.setAttribute("aria-pressed", String(b.textContent === current.ID)),
    );
    $("#after").setAttribute("aria-pressed", String(version === "After"));
    $("#before").setAttribute("aria-pressed", String(version === "Before"));
    $("#flow").setAttribute("class", review ? "approve" : "skip");
    $("#threshold").textContent =
      version === "Before" ? "Over 10M?" : "Over 50M?";
    $("#token").setAttribute("cx", review ? 342 : 262);
    $("#token").setAttribute("cy", review ? 106 : 192);
    $(".result").classList.toggle("bad", bad);
    $("#verdict").textContent = bad ? "Policy violation" : "Policy passed";
    $("#explain").textContent =
      current.ID +
      " VND " +
      (review
        ? "went to the manager before payment."
        : bad
          ? "skipped a required approval."
          : "can skip approval under the policy.");
  }
  draw();
}
fetch("verify.json")
  .then((r) => r.json())
  .then(mount)
  .catch(() => {
    $("#verdict").textContent =
      "Sample unavailable. Download the JSON report below.";
  });
