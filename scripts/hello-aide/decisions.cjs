module.exports = [
  [
    "demo-endpoint",
    "GET /hello accepts a name and defaults to world. Return a JSON report.",
    "A read-only greeting needs no request body.",
  ],
  [
    "demo-auth",
    "Use HTTP Basic with a static test file. Challenge missing or invalid credentials with 401.",
    "Reject unauthorised requests before contacting the mock.",
  ],
  [
    "demo-scope",
    "Bind both services to loopback. Generate disposable credentials outside the source.",
    "The example is for local testing only.",
  ],
  [
    "demo-query",
    "Forward the name as an encoded query parameter to the local mock.",
    "Names can contain spaces or punctuation.",
  ],
  [
    "demo-failures",
    "Return 503 on call four and deliberately delay call eight for one second.",
    "Every fourth request fails in a predictable way.",
  ],
  [
    "demo-deadline",
    "Give each HTTP call a 250 ms deadline and continue after a timeout.",
    "One slow response should not stall the report.",
  ],
  [
    "demo-attempts",
    "Make ten sequential attempts without retries.",
    "A retry would obscure the original outcome.",
  ],
  [
    "demo-report",
    "Keep the attempt number, elapsed milliseconds, status and body for every call. Use null if no body arrived.",
    "Even an error response can contain useful information.",
  ],
  [
    "demo-tests",
    "Test authentication and verify that calls five and nine succeed after failures.",
    "Recovery is part of the contract.",
  ],
];
