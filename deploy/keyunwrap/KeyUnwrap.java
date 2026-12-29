/**
 * Decrypts one RSA-wrapped key out of MAP's v2 credential store on Fire OS 6
 * Echoes that have no LIPC (the Echo Input).
 *
 * The store keeps its AES data key wrapped under an RSA key in the Android
 * keystore, released only to the account app's uid. This runs as that uid and
 * asks the keystore to unwrap it; overdub does the AES-CBC decrypt itself. No
 * MAP class is loaded, so nothing here breaks when Amazon renames one.
 *
 * systemMain() gives the keystore the application context it needs on API 25,
 * and the provider is installed by hand because no app bind did it. The wrapped
 * key arrives on stdin, the unwrapped key leaves on stdout; nothing else is
 * printed to stdout. docs/command.md has the format and why the uid matters.
 *
 *   CLASSPATH=keyunwrap.jar app_process /data/local/tmp KeyUnwrap < wrapped
 */
import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.security.KeyStore;
import java.security.PrivateKey;
import javax.crypto.Cipher;

public final class KeyUnwrap {
    public static void main(String[] args) {
        try {
            unwrap();
        } catch (Throwable t) {
            System.err.println(t + (t.getCause() == null ? "" : ": " + t.getCause()));
            System.exit(1);
        }
    }

    private static void unwrap() throws Exception {
        Class.forName("android.os.Looper").getMethod("prepareMainLooper").invoke(null);
        Class.forName("android.app.ActivityThread").getMethod("systemMain").invoke(null);
        Class.forName("android.security.keystore.AndroidKeyStoreProvider").getMethod("install").invoke(null);

        KeyStore ks = KeyStore.getInstance("AndroidKeyStore");
        ks.load(null);
        PrivateKey pk = (PrivateKey) ks.getKey("IDENTITY_V2_STORAGE_KEYSTORE_ALIAS", null);
        if (pk == null) {
            System.err.println("no private key for alias");
            System.exit(3);
        }
        ByteArrayOutputStream bo = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        InputStream in = System.in;
        while ((n = in.read(buf)) > 0) {
            bo.write(buf, 0, n);
        }
        Cipher c = Cipher.getInstance("RSA/ECB/OAEPWithSHA-256AndMGF1Padding");
        c.init(Cipher.DECRYPT_MODE, pk);
        byte[] key = c.doFinal(bo.toByteArray());
        System.err.println("unwrapped key bytes: " + key.length);
        System.out.write(key);
        System.out.flush();
        System.exit(0);
    }
}
