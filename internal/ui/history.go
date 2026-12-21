package ui

import "armpanel/internal/sys"

const histSize = 600

type ring struct{ data []float64 }

func (r *ring) push(v float64) {
	r.data = append(r.data, v)
	if len(r.data) > histSize*2 {
		r.data = append(r.data[:0], r.data[len(r.data)-histSize:]...)
	}
}

func (r *ring) values() []float64 {
	if r == nil {
		return nil
	}
	if len(r.data) > histSize {
		return r.data[len(r.data)-histSize:]
	}
	return r.data
}

func (r *ring) max() float64 {
	m := 0.0
	for _, v := range r.values() {
		if v > m {
			m = v
		}
	}
	return m
}

// History keeps time series used by sparklines and charts.
type History struct {
	CPU     ring
	Cores   map[int]*ring
	Mem     ring
	Swap    ring
	MaxTemp ring
	Temps   map[string]*ring
	Accel   map[string]*ring // load if known, else frequency %
	NetRx   ring
	NetTx   ring
	Ifaces  map[string]*[2]ring
	DiskR   ring
	DiskW   ring
	Ctr     map[string]*ctrHist
}

// ctrHist is the per-container time series.
type ctrHist struct{ CPU, Mem, Rx, Tx, Rd, Wr ring }

func newHistory() *History {
	return &History{
		Cores:  map[int]*ring{},
		Temps:  map[string]*ring{},
		Accel:  map[string]*ring{},
		Ifaces: map[string]*[2]ring{},
		Ctr:    map[string]*ctrHist{},
	}
}

func getRing[K comparable](m map[K]*ring, k K) *ring {
	r, ok := m[k]
	if !ok {
		r = &ring{}
		m[k] = r
	}
	return r
}

func (h *History) add(s *sys.Snapshot) {
	h.CPU.push(s.CPU.Total)
	for _, c := range s.CPU.Cores {
		getRing(h.Cores, c.ID).push(c.Usage)
	}
	h.Mem.push(s.Mem.UsedPct)
	h.Swap.push(s.Mem.SwapPct)
	h.MaxTemp.push(s.Thermal.Max)
	for _, z := range s.Thermal.Zones {
		getRing(h.Temps, z.Name).push(z.Temp)
	}
	for _, a := range s.Accel {
		v := a.Load
		if v < 0 {
			v = a.FreqPct()
		}
		getRing(h.Accel, a.Name).push(v)
	}
	var rx, tx float64
	for _, n := range s.Net {
		if n.Kind == "loopback" {
			continue
		}
		rx += n.RxBps
		tx += n.TxBps
		r, ok := h.Ifaces[n.Name]
		if !ok {
			r = &[2]ring{}
			h.Ifaces[n.Name] = r
		}
		r[0].push(n.RxBps)
		r[1].push(n.TxBps)
	}
	h.NetRx.push(rx)
	h.NetTx.push(tx)
	var rd, wr float64
	for _, b := range s.Blocks {
		if b.Kind == "zram" {
			continue
		}
		rd += b.ReadBps
		wr += b.WriteBps
	}
	h.DiskR.push(rd)
	h.DiskW.push(wr)
	seen := map[string]bool{}
	for _, ct := range s.Containers.Running() {
		seen[ct.ID] = true
		ch, ok := h.Ctr[ct.ID]
		if !ok {
			ch = &ctrHist{}
			h.Ctr[ct.ID] = ch
		}
		ch.CPU.push(ct.CPU)
		ch.Mem.push(float64(ct.MemUsage))
		ch.Rx.push(ct.NetRxBps)
		ch.Tx.push(ct.NetTxBps)
		ch.Rd.push(ct.BlkRBps)
		ch.Wr.push(ct.BlkWBps)
	}
	for id := range h.Ctr {
		if !seen[id] {
			delete(h.Ctr, id)
		}
	}
}
