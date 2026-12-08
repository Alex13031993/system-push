// SPDX-License-Identifier: Apache-2.0

package org.systempush.integration;
import android.app.Activity;
import android.os.Bundle;
import android.widget.TextView;
import org.systempush.sdk.SystemPush;
public final class MainActivity extends Activity {
 public void onCreate(Bundle state){super.onCreate(state);TextView t=new TextView(this);try{t.setText("Native API "+SystemPush.inspect(this).apiVersion());}catch(Exception e){t.setText("System Push unavailable on this platform");}setContentView(t);}
}
