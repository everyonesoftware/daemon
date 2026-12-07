import fs from 'node:fs';import path from 'node:path';import {createHash} from 'node:crypto';import {fileURLToPath} from 'node:url';import {inflateSync,deflateSync} from 'node:zlib';
const root=fileURLToPath(new URL('../../',import.meta.url));
const assets=path.join(root,'apps/windows/Daemon.App/Assets');
const catalog=JSON.parse(fs.readFileSync(path.join(assets,'Daemon/themes.json')));
const source=fs.readFileSync(process.argv[3]??path.join(assets,'Daemon',`${catalog.default}.png`));
const width=source.readUInt32BE(16),height=source.readUInt32BE(20);if(source[24]!==8||source[25]!==6||source[28]!==0)throw Error('Expected noninterlaced RGBA8 brand artwork');
let data=[];for(let o=8;o<source.length;){let n=source.readUInt32BE(o),type=source.toString('ascii',o+4,o+8);if(type==='IDAT')data.push(source.subarray(o+8,o+8+n));o+=n+12;}
const raw=inflateSync(Buffer.concat(data)),pixels=Buffer.alloc(width*height*4),stride=width*4;
const paeth=(a,b,c)=>{const p=a+b-c,pa=Math.abs(p-a),pb=Math.abs(p-b),pc=Math.abs(p-c);return pa<=pb&&pa<=pc?a:pb<=pc?b:c;};
for(let y=0;y<height;y++){let filter=raw[y*(stride+1)];for(let x=0;x<stride;x++){let a=x>=4?pixels[y*stride+x-4]:0,b=y?pixels[(y-1)*stride+x]:0,c=y&&x>=4?pixels[(y-1)*stride+x-4]:0;pixels[y*stride+x]=(raw[y*(stride+1)+1+x]+([0,a,b,Math.floor((a+b)/2),paeth(a,b,c)][filter]??(()=>{throw Error('PNG filter');})()))&255;}}
function crc(bytes){let n=0xffffffff;for(const b of bytes){n^=b;for(let i=0;i<8;i++)n=(n>>>1)^((n&1)?0xedb88320:0);}return(n^0xffffffff)>>>0;}
function chunk(type,bytes){let b=Buffer.alloc(bytes.length+12);b.writeUInt32BE(bytes.length);b.write(type,4);bytes.copy(b,8);b.writeUInt32BE(crc(b.subarray(4,-4)),b.length-4);return b;}
function png(size) {
 const row = 1 + size * 4;
 const data = Buffer.alloc(size * row);
 for (let y = 0; y < size; y++) for (let x = 0; x < size; x++) {
  let r = 0, g = 0, b = 0, alpha = 0, count = 0;
  for (let sy = Math.floor(y * height / size); sy < Math.floor((y + 1) * height / size); sy++) {
   for (let sx = Math.floor(x * width / size); sx < Math.floor((x + 1) * width / size); sx++) {
    const p = (sy * width + sx) * 4, a = pixels[p + 3];
    r += pixels[p] * a;
    g += pixels[p + 1] * a;
    b += pixels[p + 2] * a;
    alpha += a;
    count++;
   }
  }
  // Average covered colors separately so transparent samples don't darken the edge.
  const p = y * row + 1 + x * 4;
  data[p + 3] = Math.round(alpha / count);
  if (data[p + 3]) {
   data[p] = Math.round(r / alpha);
   data[p + 1] = Math.round(g / alpha);
   data[p + 2] = Math.round(b / alpha);
  }
 }
 const header = Buffer.alloc(13);
 header.writeUInt32BE(size);
 header.writeUInt32BE(size, 4);
 header[8] = 8;
 header[9] = 6;
 return Buffer.concat([source.subarray(0,8),chunk('IHDR',header),chunk('IDAT',deflateSync(data,{level:9})),chunk('IEND',Buffer.alloc(0))]);
}
const sizes=[16,24,32,48,64,128,256],frames=sizes.map(png);let ico=Buffer.alloc(6+16*sizes.length);ico.writeUInt16LE(1,2);ico.writeUInt16LE(sizes.length,4);let offset=ico.length;for(let i=0;i<sizes.length;i++){let at=6+16*i;ico[at]=ico[at+1]=sizes[i]===256?0:sizes[i];ico.writeUInt16LE(1,at+4);ico.writeUInt16LE(32,at+6);ico.writeUInt32LE(frames[i].length,at+8);ico.writeUInt32LE(offset,at+12);offset+=frames[i].length;}
const out=process.argv[2]??assets;
const icoBytes=Buffer.concat([ico,...frames]);
if(process.argv[3]) {
 fs.writeFileSync(out,icoBytes);
} else {
fs.mkdirSync(out,{recursive:true});
const taskbarIcon=`Daemon-${createHash('sha256').update(icoBytes).digest('hex')}.ico`;
fs.writeFileSync(path.join(out,'Daemon.ico'),icoBytes);
fs.writeFileSync(path.join(out,taskbarIcon),icoBytes);
fs.writeFileSync(path.join(out,'Daemon.png'),source);console.log(`Daemon artwork: ${sizes.join(', ')}px ICO frames and original PNG; taskbar ${taskbarIcon}`);
}
