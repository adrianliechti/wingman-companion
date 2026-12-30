package download

import (
	"os"

	"golang.org/x/sys/windows"
)

func singleLink(f *os.File) (bool, error) {
	var info windows.ByHandleFileInformation
	err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info)
	return info.NumberOfLinks == 1, err
}
