package superauto

// Graph and routing fixtures declare their material scope explicitly; ownership
// symbols remain separate from the concrete file list.
func leafSizeForTest() *TaskSize {
	return &TaskSize{Files: []string{"worker.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
}

func promotedSizeForTest() *TaskSize {
	return &TaskSize{Files: []string{"a.go", "b.go", "c.go", "d.go", "e.go", "f.go", "g.go", "h.go", "i.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
}
