const assert = require("node:assert/strict");

// The dashboard includes revisions. The CLI resolves the current value for
// each topic, including updates made within the same second.
module.exports = function currentDecisions(history, current) {
  return current.map(({ topic, value, rationale }) => {
    const row = history.find(
      (d) =>
        d.topic === topic &&
        d.decision === value &&
        (d.rationale || "") === (rationale || ""),
    );
    assert(row, "Dashboard missing current decision for " + topic);
    return row;
  });
};
