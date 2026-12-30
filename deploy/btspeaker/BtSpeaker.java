/**
 * Answers the commands of Amazon's btclient that overdub uses, on a Fire OS 6
 * Echo that has no btclient (the Echo Input).
 *
 * It reads one command a line on stdin until "quit": scan, stopscan,
 * bondedlist, connectedlist, and pairconnect, connect, disconnect and unpair
 * with an address. It answers in btclient's own lines, so the daemon reads both
 * the same way. docs/api.md says why each call is made as it is.
 *
 *   CLASSPATH=btspeaker.jar app_process /data/local/tmp BtSpeaker
 */
import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStreamReader;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.text.SimpleDateFormat;
import java.util.Collection;
import java.util.Date;
import java.util.LinkedHashSet;
import java.util.Set;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

public final class BtSpeaker {
    private static final int BONDING = 11;
    private static final int BONDED = 12;
    private static final Pattern FOUND = Pattern.compile(
        "^\\S+ \\S+ I/BluetoothRemoteDevices\\( *\\d+\\): deviceFoundCallback: Remote Address is:([0-9A-F:]{17})");

    private static final Set<String> answered = new LinkedHashSet<>();

    private static Object adapter;
    private static Process logcat;

    public static void main(String[] args) {
        try {
            Class.forName("android.os.Looper").getMethod("prepareMainLooper").invoke(null);
            adapter = callStatic(Class.forName("android.bluetooth.BluetoothAdapter"), "getDefaultAdapter");
            BufferedReader in = new BufferedReader(new InputStreamReader(System.in));
            for (String line; (line = in.readLine()) != null && !line.equals("quit"); ) {
                String[] words = line.split(" ");
                run(words[0], words.length > 1 ? call(adapter, "getRemoteDevice", words[1].toUpperCase()) : null);
            }
        } catch (Throwable t) {
            System.err.println(t + (t.getCause() == null ? "" : ": " + t.getCause()));
            quit(1);
        }
        quit(0);
    }

    private static void quit(int status) {
        if (logcat != null) {
            logcat.destroy();
        }
        System.exit(status);
    }

    private static void run(String command, Object device) throws Exception {
        switch (command) {
            case "scan":
                follow();
                if ((Boolean) call(adapter, "startDiscovery")) {
                    say("ACEBT_DISCOVERY_STATE_STARTED");
                }
                break;
            case "stopscan":
                call(adapter, "cancelDiscovery");
                synchronized (answered) {
                    for (String address : answered) {
                        describe(address);
                    }
                }
                break;
            case "bondedlist":
                list("Bonded", (Collection<?>) call(adapter, "getBondedDevices"));
                break;
            case "connectedlist":
                list("Connected", (Collection<?>) call(a2dp(), "getConnectedDevices"));
                break;
            case "pairconnect":
                pair(device);
                ask(a2dp(), "connect", device);
                break;
            case "connect":
            case "disconnect":
                ask(a2dp(), command, device);
                break;
            case "unpair":
                ask(device, "removeBond");
                break;
            default:
                throw new IllegalArgumentException(command);
        }
    }

    private static void pair(Object device) throws Exception {
        if (!call(device, "getBondState").equals(BONDED)) {
            ask(device, "createBond");
        }
        boolean began = false;
        for (int state; (state = (Integer) call(device, "getBondState")) != BONDED; Thread.sleep(200)) {
            if (state == BONDING) {
                began = true;
                call(device, "setPairingConfirmation", true);
            } else if (began) {
                throw new IllegalStateException("the pairing failed");
            }
        }
        Thread.sleep(1500);
    }

    private static void follow() throws Exception {
        String since = new SimpleDateFormat("MM-dd HH:mm:ss.SSS").format(new Date());
        logcat = Runtime.getRuntime().exec(new String[] {
            "/system/bin/logcat", "-v", "time", "-T", since, "-s", "BluetoothRemoteDevices:I"});
        BufferedReader lines = new BufferedReader(new InputStreamReader(logcat.getInputStream()));
        Thread reader = new Thread(() -> {
            try {
                for (String line; (line = lines.readLine()) != null; ) {
                    Matcher found = FOUND.matcher(line);
                    if (found.find()) {
                        synchronized (answered) {
                            answered.add(found.group(1));
                        }
                    }
                }
            } catch (IOException e) {
                return;
            }
        });
        reader.setDaemon(true);
        reader.start();
    }

    private static void describe(String address) throws Exception {
        Object device = call(adapter, "getRemoteDevice", address);
        Object name = call(device, "getName");
        Object kind = call(device, "getBluetoothClass");
        say("CLI device_discovered_cback : addr: " + address);
        if (name != null) {
            say("name: " + name.toString().replaceAll("\\p{Cntrl}", " "));
        }
        if (kind != null) {
            say("Class of Device " + Integer.toHexString(kind.hashCode()));
        }
    }

    private static void list(String which, Collection<?> devices) {
        say("Got " + devices.size() + " devices for get" + which + "Devices");
        for (Object device : devices) {
            say(device.toString());
        }
    }

    private static Object a2dp() throws Exception {
        Class<?> intentClass = Class.forName("android.content.Intent");
        Object intent = intentClass.getConstructor(String.class).newInstance("android.bluetooth.IBluetoothA2dp");
        intentClass.getMethod("setClassName", String.class, String.class)
            .invoke(intent, "com.android.bluetooth", "com.android.bluetooth.a2dp.A2dpService");
        Object activities = callStatic(Class.forName("android.app.ActivityManagerNative"), "getDefault");
        Object binder = call(activities, "peekService", intent, null, "android");
        if (binder == null) {
            throw new IllegalStateException("A2dpService is not running");
        }
        return callStatic(Class.forName("android.bluetooth.IBluetoothA2dp$Stub"), "asInterface", binder);
    }

    private static void ask(Object on, String name, Object... args) throws Exception {
        if (!(Boolean) invoke(on.getClass(), on, name, args)) {
            throw new IllegalStateException("Android refused " + name);
        }
    }

    private static void say(String line) {
        System.out.println("INFO[0]: " + line);
        System.out.flush();
    }

    private static Object call(Object on, String name, Object... args) throws Exception {
        return invoke(on.getClass(), on, name, args);
    }

    private static Object callStatic(Class<?> type, String name, Object... args) throws Exception {
        return invoke(type, null, name, args);
    }

    private static Object invoke(Class<?> from, Object on, String name, Object[] args) throws Exception {
        for (Class<?> type = from; type != null; type = type.getSuperclass()) {
            for (Method method : type.getDeclaredMethods()) {
                if (!method.getName().equals(name) || method.getParameterTypes().length != args.length) {
                    continue;
                }
                method.setAccessible(true);
                try {
                    return method.invoke(on, args);
                } catch (IllegalArgumentException e) {
                    continue;
                } catch (InvocationTargetException e) {
                    throw new Exception(name, e.getCause());
                }
            }
        }
        throw new NoSuchMethodException(from + "." + name);
    }
}
