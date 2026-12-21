# Compute JA4 from the raw TLS ClientHello
Log which TLS client connects to a Go service, next to the browser it claims to be.
Time: 90 min · Needs: Go 1.24+, openssl, curl, python3, Firefox, Chromium, tshark 4.2+

## Setup
Do this once. Keep the files for later reps.
1. Create a certificate for `tickets.test`:
   ```
   openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes \
     -keyout tickets.test.key -out tickets.test.crt -days 365 \
     -subj /CN=tickets.test -addext subjectAltName=DNS:tickets.test
   ```
2. Add `127.0.0.1 tickets.test` to `/etc/hosts`.
3. Capture the handshakes while you test:
   ```
   sudo tcpdump -i lo -w kit.pcap 'tcp port 8443'
   tshark -r kit.pcap -d tcp.port==8443,tls -Y 'tls.handshake.type==1' \
     -T fields -e tcp.srcport -e tls.handshake.ja4 -e tls.handshake.extension.type
   ```

## Task
A ticket site gets thousands of login attempts per hour. Each request sends a normal browser User-Agent. One Go service terminates TLS itself, with nothing in front of it.

Before you start, write one answer: when the HTTP handler runs, what does the service still know about the client's hello?

1. Compute JA4 by hand for this hello. Write the input string of each part, then hash parts 2 and 3.
   ```
   cipher_suites  2a2a 1301 1302 1303 c02b c02f c02c c030 cca9 cca8
   extensions     5a5a 0000(server_name) 0017 ff01 000a 000b 0023 0010(alpn: h2, http/1.1)
                  0005 000d 0012 0033 002d 002b(versions: 3a3a 0304 0303) 001b 9a9a
   sig_algs       0403 0804 0401 0503 0805 0501 0806 0601
   ```
   - Check: part 2 has 9 ciphers. Part 3 has 12 extensions and 8 signature algorithms.
2. Wrap the `net.Listener`. Copy the first TLS record of each connection into a buffer. Pass every byte on unchanged.
   - Check: `curl -k https://tickets.test:8443/` still prints `ok`.
3. Parse the buffered hello and compute JA4 in your own code.
   - Check: the hello from step 1 gives your hand result.
4. Add `fp=<ja4>` to every access-log line.
   - Check: two page loads over one HTTP/2 connection log the same value.
5. Connect with curl, python3, Firefox, Chromium, and `openssl s_client` to `tickets.test` and to `127.0.0.1`. Write each client and its JA4 into `clients.md`.
   - Check: each value equals tshark's `tls.handshake.ja4` for the same source port.
6. Find the flaws in this version. Reproduce one of them.
   ```go
   var seen = map[string]string{} // client IP -> fingerprint

   cfg := &tls.Config{GetConfigForClient: func(h *tls.ClientHelloInfo) (*tls.Config, error) {
       ip, _, _ := net.SplitHostPort(h.Conn.RemoteAddr().String())
       seen[ip] = hash(h.CipherSuites, h.Extensions) // lists as received
       return nil, nil
   }}
   ```

Rules: no AI help and no fingerprinting library. Use tshark only to check your result.

## Done when
- [ ] Your step 1 result matches the answer key.
- [ ] Every log line has a fingerprint. The `openssl s_client` connection to `127.0.0.1` has `i` as its 4th character.
- [ ] Three fresh Chromium profiles show three extension orders in tshark and one JA4 in your log.
- [ ] `clients.md` has 6 rows, each checked against tshark.
- [ ] You named the flaws in step 6 and reproduced one.

## Reps
Do rep A today. Start each later rep with 5 minutes of recall on paper: the JA4 recipe, and what the service knows at each moment of a connection.

| Rep | When | Time | Do |
|---|---|---|---|
| B | +2 days | 25 min | Variant B |
| C | +1 week | 35 min | Variant C |
| D | +1 month | 60 min | Variant D |
| E | +3 months | 30 min | Variant E |

A rep is done when every check passes. Redo a failed rep from the start, without the answers. Too easy: take the next harder variant. Too hard: take Variant B.

<details><summary>Variant B · guided · 25 min</summary>

Write a Go client with `net/http` that sends a Firefox User-Agent. Add it to `clients.md`. Judge each line as consistent, mismatch or can't tell, with one reason:

| Line | Fingerprint | User-Agent |
|---|---|---|
| a | your Go client's | `Go-http-client/1.1` |
| b | your Firefox row | Chrome 131 |

Check: the Go row matches tshark. Both lines have a verdict and a reason.
</details>

<details><summary>Variant C · standard · 35 min</summary>

Add a second fingerprint from the HTTP/1.1 request: the header names in wire order and case.

Check: two Go clients with one TLS fingerprint log different HTTP fingerprints. Three requests on one keep-alive connection log three correct values.
</details>

<details><summary>Variant D · stretch · 60 min</summary>

Log the client's TCP SYN fields from inside the service: window, option order, MSS, window scale and TTL. Do not run packet capture in the service. Put a second client behind a NAT container that clamps the MSS to 1360.

Check: client 1's values equal tshark's. Client 2 shows MSS 1360 and a TTL one lower.
</details>

<details><summary>Variant E · confusable neighbour · 30 min</summary>

Run four TLS servers on ports 8441 to 8444: your service, `openssl s_server -www`, nginx, and a second small Go program. Group them by TLS implementation. Use only handshakes you start with `openssl s_client`.

Check: a table of probes by servers, and the grouping with its evidence.
</details>

<details><summary>Hints</summary>

1. JA4 ignores GREASE values (`0x?a?a`) everywhere. The version comes from supported_versions.
2. One `Read()` can return part of a hello. Read the length from the 5-byte record header first.
3. Feed your parser the step 1 hello as bytes before you connect it to the listener.
4. Store a pointer to your connection in `http.Server.ConnContext`. Read the value in the handler, after the handshake.
5. Chromium changes its extension order on every connection. Your sort must remove that.
6. Run the code with `go run -race` and send 50 parallel requests.
</details>

<details><summary>Answers</summary>

Step 1:
- Part 1: `t13d0914h2`
- Part 2 input: `1301,1302,1303,c02b,c02c,c02f,c030,cca8,cca9`, hash `f91f431d341e`
- Part 3 input: `0005,000a,000b,000d,0012,0017,001b,0023,002b,002d,0033,ff01_0403,0804,0401,0503,0805,0501,0806,0601`, hash `bc9a4605e104`
- JA4: `t13d0914h2_f91f431d341e_bc9a4605e104`

Key ideas:
- The hello exists in your process only while the TLS library parses it. `r.TLS` holds what the server chose, not what the client offered.
- JA4 drops GREASE, sorts ciphers and extensions, and keeps signature algorithms in their original order.
- Part 1 counts server_name and ALPN. Part 3 leaves them out.
- Every hop that terminates TLS replaces the client's hello with its own.

Common mistakes:
- Computing the fingerprint from `r.TLS` or `ConnectionState`.
- Taking the version from `legacy_version` (`0303`).
- Hex in uppercase or without leading zeros: `a` instead of `000a`.

Step 6 flaws:
- The map is keyed by client IP. Clients behind one NAT overwrite each other.
- Parallel handshakes write the map at the same time. Under load the runtime crashes with "concurrent map writes".
- The map never shrinks.
- The lists are hashed as received, with GREASE. Chromium gets a new value on every connection.

Reference outline: wrap the listener so `Accept()` returns a `helloConn`. It copies reads into a buffer until the hello is complete, then computes and stores the value. Serve with `srv.ServeTLS(ln, crt, key)`. In `ConnContext`, unwrap `c.(*tls.Conn).NetConn().(*helloConn)` and put the pointer in the context.

Variants:
- B: line a is consistent, an honest library. Line b is a mismatch from a real browser with a changed User-Agent.
- C: read the raw HTTP/1.1 bytes on the same wrapped connection. `r.Header` has lost wire order and case.
- D: set `TCP_SAVE_SYN` on the listener and read `TCP_SAVED_SYN` once per connection. MSS and TTL describe the path, not the client.
- E: the two Go programs group together, because you fingerprint the TLS stack, not the application. A server's reply depends on the hello you send, so vary one probe at a time.
</details>
