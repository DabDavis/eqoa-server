// Local collision geometry for framing a shot in the editor. The scene JSON
// carries only camera marks. A server never streams this mesh to a player.
function arenaPreview(canvas, encoded) {
  if (!encoded) return null;
  const gl = canvas.getContext("webgl", { alpha: false, antialias: true });
  if (!gl) return null;

  function shader(type, source) {
    const handle = gl.createShader(type);
    gl.shaderSource(handle, source);
    gl.compileShader(handle);
    if (!gl.getShaderParameter(handle, gl.COMPILE_STATUS)) throw Error(gl.getShaderInfoLog(handle));
    return handle;
  }

  const program = gl.createProgram();
  gl.attachShader(
    program,
    shader(
      gl.VERTEX_SHADER,
      `
    attribute vec3 point;
    attribute vec3 normal;
    uniform vec3 eye, right, up, forward;
    uniform vec2 lens;
    varying vec3 color;
    void main() {
      vec3 offset = point - eye;
      float depth = dot(offset, forward);
      gl_Position = vec4(dot(offset, right) * lens.x, dot(offset, up) * lens.y,
                         depth * 1.001 - 0.25, depth);
      float light = abs(dot(normal, normalize(vec3(-0.36, 0.79, 0.49))));
      vec3 stone = mix(vec3(0.16, 0.22, 0.27), vec3(0.57, 0.63, 0.65), light);
      vec3 fog = vec3(0.06, 0.11, 0.14);
      color = mix(stone, fog, clamp(depth / 125.0, 0.0, 0.86));
    }`,
    ),
  );
  gl.attachShader(
    program,
    shader(
      gl.FRAGMENT_SHADER,
      `
    precision mediump float;
    varying vec3 color;
    void main() { gl_FragColor = vec4(color, 1.0); }`,
    ),
  );
  gl.linkProgram(program);
  if (!gl.getProgramParameter(program, gl.LINK_STATUS)) throw Error(gl.getProgramInfoLog(program));

  const bytes = Uint8Array.from(atob(encoded), (c) => c.charCodeAt(0));
  const vertices = new Float32Array(bytes.buffer);
  const normals = new Float32Array(vertices.length);
  const minus = (a, b) => [a[0] - b[0], a[1] - b[1], a[2] - b[2]];
  const cross = (a, b) => [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]];
  const unit = (v) => {
    const length = Math.hypot(...v) || 1;
    return v.map((n) => n / length);
  };
  for (let i = 0; i < vertices.length; i += 9) {
    const a = vertices.subarray(i, i + 3),
      b = vertices.subarray(i + 3, i + 6),
      c = vertices.subarray(i + 6, i + 9);
    const n = unit(cross(minus(b, a), minus(c, a)));
    for (let j = 0; j < 9; j += 3) normals.set(n, i + j);
  }
  gl.useProgram(program);
  for (const [name, data] of [
    ["point", vertices],
    ["normal", normals],
  ]) {
    const buffer = gl.createBuffer(),
      location = gl.getAttribLocation(program, name);
    gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
    gl.bufferData(gl.ARRAY_BUFFER, data, gl.STATIC_DRAW);
    gl.vertexAttribPointer(location, 3, gl.FLOAT, false, 0, 0);
    gl.enableVertexAttribArray(location);
  }
  const uniform = Object.fromEntries(
    ["eye", "right", "up", "forward", "lens"].map((name) => [name, gl.getUniformLocation(program, name)]),
  );
  gl.enable(gl.DEPTH_TEST);
  gl.clearColor(0.06, 0.11, 0.14, 1);
  const focal = 1 / Math.tan((55 * Math.PI) / 360);
  return (pose, width, height) => {
    const dpi = Math.min(window.devicePixelRatio || 1, 2);
    const w = Math.max(1, Math.round(width * dpi)),
      h = Math.max(1, Math.round(height * dpi));
    if (canvas.width !== w || canvas.height !== h) {
      canvas.width = w;
      canvas.height = h;
    }
    const forward = unit(minus(pose.look, pose.eye));
    const right = unit(cross(forward, [0, 1, 0])),
      up = cross(right, forward);
    gl.viewport(0, 0, w, h);
    gl.clear(gl.COLOR_BUFFER_BIT | gl.DEPTH_BUFFER_BIT);
    gl.uniform3fv(uniform.eye, pose.eye);
    gl.uniform3fv(uniform.forward, forward);
    gl.uniform3fv(uniform.right, right);
    gl.uniform3fv(uniform.up, up);
    gl.uniform2f(uniform.lens, (focal * h) / w, focal);
    gl.drawArrays(gl.TRIANGLES, 0, vertices.length / 3);
  };
}
