This is tinygo.org/x/bluetooth v0.17.0 (BSD licence, see LICENSE) with one
change in `gap_windows.go`: `Adapter.Connect` passes the random address type
to Windows when `Address.IsRandom()` is set. Upstream ignores that bit on
Windows. Tests, examples and the SoftDevice headers are omitted.
