# Provider invokes public framework API by name on OEM platforms.
-keep class android.app.push.SystemPushManager { public *; }
-keep interface android.app.push.SystemPushManager$MessageListener { *; }
