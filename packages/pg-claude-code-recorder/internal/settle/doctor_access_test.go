package settle

// Test access to the doctor's own state, so the tests do not name where it lives.

func (s *Settler) doctorSeamRef() *doctorSeam { return &s.doctor.seam }

func (s *Settler) loadCursor() DoctorCursor { return s.doctor.loadCursor() }
