# Doctor

A standalone Go package for component-owned diagnostics and verified repairs.
The implementation imports only the Go standard library. It lives in the
existing AIDE module and has no dependencies on the host application.

Each component returns one or more `doctor.Check` values. Assemble them once
with `doctor.New(checks...)`. The registry rejects duplicate names, missing
prerequisites and cycles before it calls any code. `List()` describes the
available checks and fixes without running them.

```go
registry, err := doctor.New(storage.Checks()...)
if err != nil {
    return err
}
report, err := registry.Run(ctx, doctor.Options{Only: []string{"cache"}})
```

See [the executable example](doctor_test.go) for a complete check and fix.

- A check's `Requires` names other checks. Their results arrive in `Inputs`.
  An error or skipped prerequisite blocks dependent checks. A warning still
  provides usable evidence. Unrelated checks continue.
- Each run collects fresh evidence. Results are shared within a run. Keep
  confidential or typed data in `Evidence`, which is excluded from JSON.
  Only include safe information in messages, fields, actions and fix errors.
- Use `Action` for manual remediation. For automation, declare a `Fix` and
  return `Repairable: true` only for a specific condition the fix understands.
  The caller must also pass the ID in `Options.Apply`. With `Only`, implicit
  prerequisites cannot be repaired unless explicitly selected too.
- Apply must recheck its preconditions, be idempotent and affect only its own
  resource. The runner verifies success by calling the check again with the
  same prerequisite snapshot. Collect the mutable observation in that check.
  Only an `OK` result becomes `fixed`. Later checks see the verified evidence.
- Callbacks run synchronously and must honor context cancellation. A canceled
  run can return partial findings. Operations already completed stay applied. If cancellation prevents
  verification, the finding reports an error and recommends a fresh check.

Run `go test -race ./pkg/doctor` from the aide module.
