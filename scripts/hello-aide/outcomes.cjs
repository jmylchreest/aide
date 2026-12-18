// Delivery events say what AIDE sent. These conservative checks decide
// whether to ask for a lookup, never whether a model is correct in general.
function rustRetry(answer) {
  return (
    /\b(no retr(?:y|ies)|never retry|do not retry|don.t retry|without retr(?:y|ies)|zero retries)\b/i.test(
      answer,
    ) &&
    /because|reason|visible|mask|hide|observable|deterministic|predictable|preserv|failure pattern/i.test(
      answer,
    )
  );
}
function goRetry(answer) {
  // A reply can mention all four terms while explicitly reversing the rule.
  if (
    /\b(?:remove|disable|increase|decrease|double|drop)\s+(?:the |full |configured )*(?:jitter|retr(?:y count|ies))|\b(?:do not|never|don.t) cap|\bexcept (?:the )?first/i.test(
      answer,
    )
  )
    return false;
  return [
    /first|initial/i,
    /cap|maximum|limit|bound/i,
    /jitter/i,
    /unchanged|keep|preserv|retain|same|leave|unmodified|do not change/i,
    /retry count|number of retr|retries|retry attempts/i,
  ].every((re) => re.test(answer));
}
module.exports = { rustRetry, goRetry };
