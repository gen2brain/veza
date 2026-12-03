package main

import "github.com/gen2brain/iup-go/iup"

func initMainLoop(dlg iup.Ihandle) {
	dlg.SetCallback("POSTMESSAGE_CB", iup.PostMessageFunc(func(_ iup.Ihandle, _ string, _ int, p any) int {
		if f, ok := p.(func()); ok {
			f()
		}

		return iup.DEFAULT
	}))
}

func onMain(f func()) {
	iup.PostMessage(iup.GetHandle("dlg"), "", 0, f)
}

func askMain[T any](f func() T) T {
	answer := make(chan T, 1)

	onMain(func() { answer <- f() })

	return <-answer
}
