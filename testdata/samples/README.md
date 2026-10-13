# Masked samples (git-ignored)

Everything in this folder except this README is ignored by git. Put **masked**
copies of real exports here (see `docs/PHASE0.md`):

```
testdata/samples/
  tbc/   tbc-YYYY-MM.xlsx      TBC statement exports (masked with cmd/mask)
  bog/   bog-YYYY-MM.xlsx      Bank of Georgia statement exports
  sms/   sms.txt               SMS / push / Google Wallet samples
```

Golden tests in `internal/parse` will load these files when present and skip
when they're missing, so the test suite still runs on a fresh checkout.
