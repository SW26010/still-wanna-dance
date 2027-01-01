package toast

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	managerClass   = "Windows.UI.Notifications.ToastNotificationManager"
	managerIID     = "{50AC103F-D235-4598-BBEF-98FE4D1A3AD4}" // IToastNotificationManagerStatics
	toastClass     = "Windows.UI.Notifications.ToastNotification"
	factoryIID     = "{04124B20-82C6-4229-B109-FD9ED4662B53}" // IToastNotificationFactory
	xmlDocumentIID = "{F7F3A506-1E87-42D6-BCFB-B8C809FA5494}" // IXmlDocument
	xmlIOIID       = "{6CD0E74E-EE65-4489-9EBF-CA43E87BA637}" // IXmlDocumentIO
)

var (
	combase        = windows.NewLazySystemDLL("combase.dll")
	roInitialize   = combase.NewProc("RoInitialize")
	roUninitialize = combase.NewProc("RoUninitialize")
	roActivate     = combase.NewProc("RoActivateInstance")
	roFactory      = combase.NewProc("RoGetActivationFactory")
	createString   = combase.NewProc("WindowsCreateString")
	deleteString   = combase.NewProc("WindowsDeleteString")
)

func show(id, content string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const roInitMultithreaded = 1
	hr, _, _ := roInitialize.Call(roInitMultithreaded)
	if err := checkHR("RoInitialize", hr); err != nil {
		return err
	}
	defer roUninitialize.Call() // Also balance S_FALSE.

	toast, err := newToast(content)
	if err != nil {
		return err
	}
	defer toast.release()
	if err := ensureIdentity(id); err != nil {
		return fmt.Errorf("toast: register display name: %w", err)
	}
	manager, err := factory(managerClass, managerIID)
	if err != nil {
		return err
	}
	defer manager.release()
	app, err := newString(id)
	if err != nil {
		return err
	}
	defer deleteString.Call(app)
	var notifier *object
	hr, _, _ = syscall.SyscallN(manager.vtbl.second, uintptr(unsafe.Pointer(manager)), app, uintptr(unsafe.Pointer(&notifier)))
	if err := checkHR("CreateToastNotifierWithId", hr); err != nil {
		return err
	}
	defer notifier.release()
	hr, _, _ = syscall.SyscallN(notifier.vtbl.first, uintptr(unsafe.Pointer(notifier)), uintptr(unsafe.Pointer(toast)))
	return checkHR("IToastNotifier.Show", hr)
}

func newToast(content string) (*object, error) {
	class, err := newString("Windows.Data.Xml.Dom.XmlDocument")
	if err != nil {
		return nil, err
	}
	defer deleteString.Call(class)
	var instance *object
	hr, _, _ := roActivate.Call(class, uintptr(unsafe.Pointer(&instance)))
	if err := checkHR("RoActivateInstance(XmlDocument)", hr); err != nil {
		return nil, err
	}
	defer instance.release()
	loader, err := instance.query(xmlIOIID)
	if err != nil {
		return nil, err
	}
	defer loader.release()
	xml, err := newString(content)
	if err != nil {
		return nil, err
	}
	defer deleteString.Call(xml)
	hr, _, _ = syscall.SyscallN(loader.vtbl.first, uintptr(unsafe.Pointer(loader)), xml)
	if err := checkHR("IXmlDocumentIO.LoadXml", hr); err != nil {
		return nil, err
	}
	// The factory requires IXmlDocument, which may differ from the activated IInspectable.
	doc, err := instance.query(xmlDocumentIID)
	if err != nil {
		return nil, err
	}
	defer doc.release()
	f, err := factory(toastClass, factoryIID)
	if err != nil {
		return nil, err
	}
	defer f.release()
	var toast *object
	hr, _, _ = syscall.SyscallN(f.vtbl.first, uintptr(unsafe.Pointer(f)), uintptr(unsafe.Pointer(doc)), uintptr(unsafe.Pointer(&toast)))
	if err := checkHR("IToastNotificationFactory.CreateToastNotification", hr); err != nil {
		return nil, err
	}
	return toast, nil
}

// WinRT ABI prefix (inspectable.h, windows.ui.notifications.h and
// windows.data.xml.dom.h). LoadXml, CreateToastNotification and Show each
// occupy the first slot after IInspectable on their respective interfaces.
// CreateToastNotifierWithId follows CreateToastNotifier in the second slot.
type object struct {
	vtbl *struct {
		queryInterface, addRef, release             uintptr
		getIIDs, getRuntimeClassName, getTrustLevel uintptr
		first, second                               uintptr
	}
}

func (o *object) query(iid string) (*object, error) {
	guid, err := windows.GUIDFromString(iid)
	if err != nil {
		return nil, err
	}
	var result *object
	hr, _, _ := syscall.SyscallN(o.vtbl.queryInterface, uintptr(unsafe.Pointer(o)), uintptr(unsafe.Pointer(&guid)), uintptr(unsafe.Pointer(&result)))
	if err := checkHR("QueryInterface("+iid+")", hr); err != nil {
		return nil, err
	}
	return result, nil
}

func (o *object) release() {
	syscall.SyscallN(o.vtbl.release, uintptr(unsafe.Pointer(o)))
}

func factory(class, iid string) (*object, error) {
	guid, err := windows.GUIDFromString(iid)
	if err != nil {
		return nil, err
	}
	name, err := newString(class)
	if err != nil {
		return nil, err
	}
	defer deleteString.Call(name)
	var f *object
	hr, _, _ := roFactory.Call(name, uintptr(unsafe.Pointer(&guid)), uintptr(unsafe.Pointer(&f)))
	if err := checkHR("RoGetActivationFactory("+class+")", hr); err != nil {
		return nil, err
	}
	return f, nil
}

func newString(s string) (uintptr, error) {
	units, err := windows.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	var h uintptr
	hr, _, _ := createString.Call(uintptr(unsafe.Pointer(&units[0])), uintptr(len(units)-1), uintptr(unsafe.Pointer(&h)))
	return h, checkHR("WindowsCreateString", hr)
}

func checkHR(operation string, hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("toast: %s HRESULT 0x%08x", operation, uint32(hr))
	}
	return nil
}
