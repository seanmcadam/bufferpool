# bufferpool

Reusable `[]byte` buffers for Go. Each `Pool` is independent: `New` and `NewWithOptions` allocate a pool with no global singleton and no background goroutine.

```go
import "github.com/seanmcadam/bufferpool/v2"

p := bufferpool.New()
b, err := p.Get()
if err != nil {
    return err
}
if _, err := b.Write([]byte("payload")); err != nil {
    return err
}
data, err := b.Data() // defensive copy; safe after ReturnToPool
if err != nil {
    return err
}
if err := b.ReturnToPool(); err != nil {
    return err
}
_ = data
```

## Ownership

- `Get` checks a buffer out of the pool. The caller owns it until `ReturnToPool`.
- `Data` returns a copy. Mutating that slice, or returning and reusing the buffer, does not change previously returned bytes.
- After `ReturnToPool`, further operations on that `*Buffer` return `ErrInactiveBuffer`. A second or concurrent return also returns `ErrInactiveBuffer` and does not decrement `Count` again.
- Buffers whose capacity exceeds `MaxCap` (default 64 KiB) are zeroed and discarded instead of being reused.
- Nil `*Pool` / `*Buffer` receivers return `ErrNilPool` / `ErrNilBuffer`. `Count` on a nil pool is `0`.

`Write` implements `io.Writer`, so `fmt.Fprintf` and `io.Copy` work directly on a checked-out buffer.

## License

This project is licensed under the GNU General Public License v2.0 only (`GPL-2.0-only`). See [LICENSE](LICENSE).
