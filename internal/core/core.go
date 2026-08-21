// Package core is the small public facade used by the native CPA adapter.
// Runtime implementation details live in the runtime package.
package core

import "github.com/onevent/cpa-usage-statistics/internal/core/runtime"

const ABIVersion = runtime.ABIVersion

func Dispatch(method string, raw []byte) ([]byte, error) { return runtime.Dispatch(method, raw) }
func MarshalError(code, message string, status int) []byte {
	return runtime.MarshalError(code, message, status)
}
func SetHostCaller(caller func(string, []byte) ([]byte, error)) { runtime.SetHostCaller(caller) }
func Shutdown()                                                 { runtime.Shutdown() }
