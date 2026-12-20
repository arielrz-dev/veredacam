# Acceso remoto seguro desde fuera de casa (Tailscale)

Esta guía permite ver tus cámaras en vivo, escuchar el micrófono, usar los controles remotos y reproducir grabaciones `.mp4` desde tu celular personal (4G/5G u otro Wi-Fi) **sin abrir ningún puerto en el router ni pagar un VPS**.

## Por qué Tailscale
- Crea una VPN privada cifrada (WireGuard) únicamente entre los dispositivos con tu propia cuenta.
- Tu PC y tus cámaras siguen siendo **100 % invisibles desde Internet**.
- No requiere modificar tu router ni contratar IP fija.

## Configuración en 3 pasos (una sola vez)

### 1. Instalar Tailscale en la PC monitor y en tu celular personal
1. Instalá **Tailscale** en tu PC Windows desde https://tailscale.com/download e iniciá sesión.
2. Instalá **Tailscale** en tu celular personal (Android o iOS) e iniciá sesión con la **misma cuenta**.
3. *No hace falta instalar Tailscale en los celulares cámara (TCL / Samsung J6+)*, porque ellos siguen enviando video por tu Wi-Fi local hacia la PC.

### 2. Habilitar regla de Firewall solo para Tailscale
Ejecutá una vez como Administrador:
```powershell
deploy\setup-tailscale-remote.ps1
```
Esto permite únicamente el tráfico proveniente del rango privado de Tailscale (`100.64.0.0/10`) hacia el visor (`TCP 8080`) y los paquetes de video WebRTC (`UDP 8189`).

### 3. Reiniciar Veredacam y abrir desde tu celular
1. Ejecutá `deploy\stop-veredacam.ps1` y abrí de nuevo el acceso directo **Veredacam** del Escritorio (`start-veredacam.ps1` detecta automáticamente tu IP `100.x.y.z` de Tailscale y la anuncia a MediaMTX y a los orígenes permitidos del servidor Go).
2. Con **Tailscale activado** en tu celular personal, abrí el navegador en:
   ```text
   http://<IP-TAILSCALE-DE-TU-PC>:8080
   ```
3. Iniciá sesión con tu contraseña de dueño.

## Recomendación de seguridad previa
Antes de habilitar el acceso remoto, cambiá la contraseña inicial (`veredacam1234`) por una clave única de al menos 12 caracteres:
```powershell
cd server
.\bin\veredacam-server.exe --reset-password "TuClaveSeguraDe12CaracteresOMas"
```
