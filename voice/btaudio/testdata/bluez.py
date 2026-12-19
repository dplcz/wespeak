"""Private D-Bus fixture for TestBlueZPrivateBus. No system bus or hardware."""
import os
import subprocess
import sys

import dbus
import dbus.service
from dbus.mainloop.glib import DBusGMainLoop
from gi.repository import GLib

ADAPTER = "/org/bluez/hci0"
PHONE = ADAPTER + "/dev_02_00_00_00_00_01"
SOURCE = "0000110a-0000-1000-8000-00805f9b34fb"
SINK = "0000110b-0000-1000-8000-00805f9b34fb"


class Phone(dbus.service.Object):
    opened = False

    @dbus.service.method("org.bluez.Device1", in_signature="s", out_signature="")
    def ConnectProfile(self, uuid):
        assert uuid == SOURCE and not self.opened
        self.opened = True

    @dbus.service.method("org.bluez.Device1", in_signature="s", out_signature="")
    def DisconnectProfile(self, uuid):
        assert uuid == SOURCE and self.opened
        self.opened = False


class Manager(dbus.service.Object):
    @dbus.service.method("org.freedesktop.DBus.ObjectManager", in_signature="", out_signature="a{oa{sa{sv}}}")
    def GetManagedObjects(self):
        objects = {
            ADAPTER: {"org.bluez.Adapter1": {
                "Powered": True, "UUIDs": dbus.Array([SINK], signature="s"),
            }},
            PHONE: {"org.bluez.Device1": {
                "Adapter": dbus.ObjectPath(ADAPTER), "Paired": True,
                "Alias": "Test Phone", "UUIDs": dbus.Array([SOURCE], signature="s"),
            }},
        }
        if phone.opened:
            objects[PHONE + "/fd0"] = {"org.bluez.MediaTransport1": {
                "Device": dbus.ObjectPath(PHONE), "UUID": SINK, "State": "idle",
            }}
        return objects


DBusGMainLoop(set_as_default=True)
bus = dbus.SessionBus()
name = dbus.service.BusName("org.bluez", bus=bus, do_not_queue=True)
phone = Phone(bus, PHONE)
manager = Manager(bus, "/")
loop = GLib.MainLoop()
child = subprocess.Popen([sys.argv[1], "-test.run=^TestBlueZPrivateBus$", "-test.v"],
                         env={**os.environ, "WESPEAK_TEST_BLUEZ": "private"})


def check_child():
    if child.poll() is None:
        return True
    loop.quit()
    return False


GLib.timeout_add(50, check_child)
loop.run()
sys.exit(child.returncode or int(phone.opened))
