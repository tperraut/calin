package secret

import "sync"

type SnapshotWriter[T any] struct {
	writer    sync.Mutex
	persisted uint64
}

// Save returns with mu held as on entry. Only the writer takes both locks.
func (w *SnapshotWriter[T]) Save(mu *sync.Mutex, target uint64, due func() bool, snapshot func() (T, uint64), write func(T) error) (bool, error) {
	if target <= w.persisted || !due() {
		return false, nil
	}
	mu.Unlock()
	w.writer.Lock()
	defer w.writer.Unlock()
	mu.Lock()
	if target <= w.persisted || !due() {
		return false, nil
	}
	file, generation := snapshot()
	mu.Unlock()
	err := write(file)
	mu.Lock()
	if err != nil {
		return false, err
	}
	w.persisted = generation
	return true, nil
}
