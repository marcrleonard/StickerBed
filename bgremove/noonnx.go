//go:build !onnx

package bgremove

func infer([]float32) ([]float32, error) { return nil, ErrUnavailable }
