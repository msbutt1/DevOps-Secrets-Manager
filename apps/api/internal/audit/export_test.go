package audit

// HashedColumns and SetVerifyBatchSize are exposed to the integration tests.
var HashedColumns = hashedColumns

func SetVerifyBatchSize(n int) (restore func()) {
	old := verifyBatchSize
	verifyBatchSize = n
	return func() { verifyBatchSize = old }
}
